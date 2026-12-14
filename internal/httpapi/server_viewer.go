package httpapi

// 视图投影的实现已搬到 internal/app（服务层），这里只留同名薄壳：
// 老调用点和既有测试继续用这些名字，真正逻辑只有一份。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func trackForViewer(t core.Obj) core.Obj { return app.TrackForViewer(t) }

func viewerAlbum(a core.Obj) core.Obj { return app.ViewerAlbum(a) }

func viewerAlbums(v interface{}) interface{} { return app.ViewerAlbums(v) }

func libraryForViewer(lib core.Obj) core.Obj { return app.LibraryForViewer(lib) }

func viewerSkeleton(lib core.Obj) core.Obj { return app.ViewerSkeleton(lib) }
