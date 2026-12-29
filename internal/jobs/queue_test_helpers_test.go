package jobs

import "github.com/fanyan1026/MusicLibDoc/internal/jobruntime"

func resetQueue(m *Manager, items ...*Job) {
	m.Queue = jobruntime.NewQueue[*Job]()
	m.Queue.Replace(items)
}

func queueItems(m *Manager) []*Job {
	return m.Queue.Items()
}
