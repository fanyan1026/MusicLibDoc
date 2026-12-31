package repo

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

var errInjectedRows = errors.New("injected rows error")

type failRows struct {
	cols []string
	row  []driver.Value
	sent bool
	err  error
}

func (r *failRows) Columns() []string { return r.cols }
func (r *failRows) Close() error      { return nil }
func (r *failRows) Next(dest []driver.Value) error {
	if !r.sent {
		r.sent = true
		copy(dest, r.row)
		return nil
	}
	if r.err != nil {
		return r.err
	}
	return io.EOF
}

type failConn struct{ err error }

func (c *failConn) Close() error                        { return nil }
func (c *failConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unexpected prepare") }
func (c *failConn) Begin() (driver.Tx, error)           { return nil, errors.New("unexpected begin") }
func (c *failConn) QueryContext(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
	switch {
	case strings.Contains(q, "PRAGMA user_version"):
		return &failRows{cols: []string{"user_version"}, row: []driver.Value{int64(0)}}, nil
	case strings.Contains(q, "PRAGMA table_info"):
		return &failRows{
			cols: []string{"cid", "name", "type", "notnull", "dflt_value", "pk"},
			row:  []driver.Value{int64(0), "id", "TEXT", int64(0), nil, int64(1)},
			err:  c.err,
		}, nil
	case strings.Contains(q, "COALESCE(lossless_level"):
		return &failRows{
			cols: []string{"tkey", "lossless_level", "extra_json"},
			row:  []driver.Value{"k1", "", "{}"},
			err:  c.err,
		}, nil
	default:
		return &failRows{
			cols: []string{"tkey", "title", "name", "album", "artist", "path"},
			row:  []driver.Value{"k1", "t", "n", "a", "ar", "p"},
			err:  c.err,
		}, nil
	}
}

type failConnector struct{ conn *failConn }

func (c failConnector) Connect(context.Context) (driver.Conn, error) { return c.conn, nil }
func (c failConnector) Driver() driver.Driver                        { return failDriver{} }

type failDriver struct{}

func (failDriver) Open(string) (driver.Conn, error) { return nil, errors.New("unexpected open") }

func newFailDB(t *testing.T, err error) *sql.DB {
	t.Helper()
	db := sql.OpenDB(failConnector{conn: &failConn{err: err}})
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestSearchNormBackfillChecksRowsErr(t *testing.T) {
	r := &sqliteRepo{db: newFailDB(t, errInjectedRows)}
	if _, err := r.readSearchNormRows(searchNormSelect, searchNormBatch); !errors.Is(err, errInjectedRows) {
		t.Fatalf("readSearchNormRows 应返回 rows.Err，实际 %v", err)
	}
}

func TestEnsureTrackColumnChecksRowsErr(t *testing.T) {
	r := &sqliteRepo{db: newFailDB(t, errInjectedRows)}
	if err := r.ensureTrackColumn("search_norm", "TEXT"); !errors.Is(err, errInjectedRows) {
		t.Fatalf("ensureTrackColumn 应返回 rows.Err，实际 %v", err)
	}
}

func TestMigrateLosslessColumnChecksRowsErr(t *testing.T) {
	r := &sqliteRepo{db: newFailDB(t, errInjectedRows)}
	if err := r.migrateLosslessColumn(); !errors.Is(err, errInjectedRows) {
		t.Fatalf("migrateLosslessColumn 应返回 rows.Err，实际 %v", err)
	}
}

func TestTrackFTSReadyDoesNotCacheTransientError(t *testing.T) {
	repo := ftsRepo(t)
	lib := codec.LibraryFromObj(map[string]any{
		"tracks": map[string]any{"k1": map[string]any{"id": "id1", "path": "/m/1.flac", "title": "Moonlight Sonata"}},
	})
	if err := repo.Save(nil, lib); err != nil {
		t.Fatal(err)
	}
	closedDB, err := sql.Open("sqlite", repo.path)
	if err != nil {
		t.Fatal(err)
	}
	if err := closedDB.Close(); err != nil {
		t.Fatal(err)
	}
	repo.db = closedDB
	repo.ftsState.Store(0)
	if repo.trackFTSReady() {
		t.Fatal("查询出错时不应判定 FTS 可用")
	}
	if got := repo.ftsState.Load(); got == 2 {
		t.Fatalf("瞬时查询错误被错误缓存为永久回退（ftsState=%d）", got)
	}
	repo.db = nil
	if err := repo.open(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = repo.Close() }()
	if !repo.trackFTSReady() {
		t.Fatal("连接恢复后应能重新探测并命中 FTS")
	}
}

func TestChangeSetTrackDetachesCallerInput(t *testing.T) {
	var ch Change
	rec := model.Track{ID: "id1", Title: "标题"}
	rec.ManualState = &model.Manual{Instrumental: true}
	ch.SetTrack("id1", rec)
	rec.Title = "调用方改写"
	if rec.ManualState != nil {
		rec.ManualState.Instrumental = false
	}
	got := ch.Tracks["id1"]
	if got == nil || got.Title != "标题" {
		t.Fatalf("SetTrack 应深拷贝输入，实际 %+v", got)
	}
	if got.ManualState == nil || !got.ManualState.Instrumental {
		t.Fatalf("SetTrack 不应与调用方共享嵌套状态: %+v", got.ManualState)
	}
}
