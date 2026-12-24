package store

import (
	"path/filepath"
	"sync"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestSQLiteRepoConcurrentLoadCloseSerialized(t *testing.T) {
	dir := t.TempDir()
	repo := &sqliteRepo{
		path:     filepath.Join(dir, "tracks.sqlite"),
		jsonPath: filepath.Join(dir, "tracks.json"),
	}
	if err := repo.Save(nil, &model.Library{}); err != nil {
		t.Fatalf("初始化曲库失败：%v", err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if _, err := repo.Load(); err != nil {
				t.Errorf("并发 Load 失败：%v", err)
			}
		}()
		go func() {
			defer wg.Done()
			if err := repo.Close(); err != nil {
				t.Errorf("并发 Close 失败：%v", err)
			}
		}()
	}
	wg.Wait()
	if _, err := repo.Load(); err != nil {
		t.Fatalf("并发结束后 Load 应仍可用：%v", err)
	}
}
