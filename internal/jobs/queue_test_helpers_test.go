package jobs

func resetQueue(m *Manager, items ...*Job) {
	m.Queue = newJobQueue()
	m.Queue.Replace(items)
}

func queueItems(m *Manager) []*Job {
	return m.Queue.Items()
}
