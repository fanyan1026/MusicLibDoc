package spectra

// 频谱谱面的持久化库存。
//
// 为什么不放进曲库记录：曲库是「每条 track 一个 JSON 行」，启动时整库加载进内存、
// 每次写库要整条重写。把 512 个点的曲线塞进去，等于给每首歌加几 KB 的常驻内存和
// 写放大，而绝大多数曲目一辈子都不会点「频谱」。所以单独开一个 SQLite 库
// data/spectra.sqlite，只在用户真的看谱面时按「曲目 id + 文件签名 + 段号」取用。
//
// 压缩方式：曲线是给人看趋势的，画布纵向 300px 覆盖 120dB，即 0.4dB/px；
// 因此按 0.5dB 一档存成 int8 足够（一段 512 字节，三条采样段 1.5KB，
// 5000 首全看一遍约 7.5MB）。频率轴是等宽网格，可由奈奎斯特还原，不必存。

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite" // 纯 Go 驱动，amd64/arm64 都能交叉编译
)

// binsCount 与 lossless.spectrumBins 必须一致；这里独立声明是为了不让存储层
// 依赖判据层的内部常量（曲线点数变化时两边会一起被测试抓出来）。
const binsCount = 512

// dbScale 是 dB 的存放倍数：存 round(db*2)，读回 v/2，即 0.5dB 一档。
const dbScale = 2

const sqlSchema = `
CREATE TABLE IF NOT EXISTS spectra(
  id   TEXT NOT NULL,
  sig  TEXT NOT NULL,
  seg  INTEGER NOT NULL,
  bins BLOB NOT NULL,
  meta TEXT NOT NULL,
  at   INTEGER NOT NULL,
  PRIMARY KEY(id,sig,seg)
) WITHOUT ROWID;`

// Row 是一段谱面。元数据按 JSON 存，曲线单独压成 int8 BLOB。
type Row struct {
	Rate      int       `json:"rate"`
	NyquistHz float64   `json:"nyquist_hz"`
	CutoffHz  float64   `json:"cutoff_hz"`
	Level     string    `json:"level"`
	Reasons   []string  `json:"reasons"`
	Segment   int       `json:"segment"`
	Segments  int       `json:"segments"`
	StartS    float64   `json:"start_s"`
	Freqs     []float64 `json:"-"` // 不存：等宽网格由奈奎斯特还原
	DB        []float64 `json:"-"`
}

// Store 是 spectra.sqlite 的句柄。所有方法并发安全。
type Store struct {
	path string
	mu   sync.Mutex
	db   *sql.DB
	bad  bool // 打开失败后不再反复重试，调用方降级到内存缓存
}

// Open 只记住路径，真正建库/建表延迟到第一次读写：服务启动时不该为了一个
// 可选功能去碰磁盘，库文件损坏也只影响这个功能。
func Open(path string) *Store {
	return &Store{path: path}
}

func (s *Store) open() (*sql.DB, error) {
	if s.db != nil {
		return s.db, nil
	}
	if s.bad {
		return nil, fmt.Errorf("频谱库不可用")
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o750); err != nil {
		s.bad = true
		return nil, err
	}
	db, err := sql.Open("sqlite", s.path)
	if err != nil {
		s.bad = true
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	for _, pragma := range []string{
		"PRAGMA busy_timeout=5000",
		"PRAGMA synchronous=NORMAL",
		"PRAGMA journal_mode=WAL",
	} {
		if _, err := db.Exec(pragma); err != nil {
			_ = db.Close()
			s.bad = true
			return nil, err
		}
	}
	if _, err := db.Exec(sqlSchema); err != nil {
		_ = db.Close()
		s.bad = true
		return nil, err
	}
	s.db = db
	return db, nil
}

// Close 关库；服务退出与测试收尾用。
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	err := s.db.Close()
	s.db = nil
	return err
}

// encodeBins 把 dB 折线压成 int8 一档 0.5dB。
// 低于 -63dB 一律按 -63 存：画布下沿是 -120dB，再深的部分没人看。
func encodeBins(db []float64) []byte {
	out := make([]byte, len(db))
	for i, v := range db {
		n := int(v * dbScale)
		if n < -126 {
			n = -126
		}
		if n > 0 {
			n = 0
		}
		out[i] = byte(int8(n))
	}
	return out
}

func decodeBins(b []byte) []float64 {
	out := make([]float64, len(b))
	for i, x := range b {
		out[i] = float64(int8(x)) / dbScale
	}
	return out
}

// freqs 由等宽网格还原，与 lossless.downsampleSpectrum 的取整口径一致。
func freqs(nyq float64, n int) []float64 {
	out := make([]float64, n)
	for i := 0; i < n; i++ {
		lo := float64(i) * nyq / float64(n)
		out[i] = float64(int(lo*10+0.5)) / 10
	}
	return out
}

// Put 写入一段谱面，并清掉同一首歌旧文件签名的行。
//
// 清理放在写路径上而不是后台任务：曲目被替换后旧谱面对谁都没用了，
// 下次看谱面时顺手删掉，库不会随着反复替换文件无限变大。
func (s *Store) Put(id, sig string, row Row) error {
	if id == "" || sig == "" || len(row.DB) == 0 {
		return fmt.Errorf("谱面参数不完整")
	}
	meta, err := json.Marshal(row)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	db, err := s.open()
	if err != nil {
		return err
	}
	if _, err := db.Exec("DELETE FROM spectra WHERE id=? AND sig<>?", id, sig); err != nil {
		return err
	}
	_, err = db.Exec(
		"INSERT INTO spectra(id,sig,seg,bins,meta,at) VALUES(?,?,?,?,?,?) "+
			"ON CONFLICT(id,sig,seg) DO UPDATE SET bins=excluded.bins,meta=excluded.meta,at=excluded.at",
		id, sig, row.Segment, encodeBins(row.DB), string(meta), time.Now().Unix(),
	)
	return err
}

// Get 取指定段号；存在时返回已还原曲线的 Row。
func (s *Store) Get(id, sig string, seg int) (Row, bool) {
	for _, r := range s.GetAll(id, sig) {
		if r.Segment == seg {
			return r, true
		}
	}
	return Row{}, false
}

// GetAll 取这首歌当前签名下已存的全部段（最多 3 条）。查「中间段」时用：
// 前端不传 seg 时后端取 segments/2，只有读到 Segments 才知道是哪一段。
func (s *Store) GetAll(id, sig string) []Row {
	if id == "" || sig == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	db, err := s.open()
	if err != nil {
		return nil
	}
	rows, err := db.Query("SELECT bins,meta FROM spectra WHERE id=? AND sig=? ORDER BY seg", id, sig)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := make([]Row, 0, 3)
	for rows.Next() {
		var bins []byte
		var meta string
		if err := rows.Scan(&bins, &meta); err != nil {
			return out
		}
		var r Row
		if err := json.Unmarshal([]byte(meta), &r); err != nil {
			continue
		}
		r.DB = decodeBins(bins)
		r.Freqs = freqs(r.NyquistHz, len(r.DB))
		out = append(out, r)
	}
	return out
}

// Count 返回已存谱面行数，供诊断与测试使用。
func (s *Store) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	db, err := s.open()
	if err != nil {
		return 0
	}
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM spectra").Scan(&n); err != nil {
		return 0
	}
	return n
}
