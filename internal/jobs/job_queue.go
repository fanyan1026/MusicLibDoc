package jobs

// jobQueue 是 Manager 的待执行任务切片。调度锁由 Manager.mu 持有，
// 这里只负责顺序维护与副本读取，不引入独立锁或泛型抽象。
type jobQueue struct {
	items []*Job
}

func newJobQueue() *jobQueue {
	return &jobQueue{}
}

func (q *jobQueue) Len() int {
	if q == nil {
		return 0
	}
	return len(q.items)
}

func (q *jobQueue) Append(j *Job) {
	q.items = append(q.items, j)
}

// Replace 用给定顺序替换队列内容，并复制入参，避免调用方后续修改切片影响队列。
func (q *jobQueue) Replace(items []*Job) {
	q.items = append(q.items[:0], items...)
}

// Items 返回队列当前元素的副本；调用方修改副本不会改变队列。
func (q *jobQueue) Items() []*Job {
	if q == nil || len(q.items) == 0 {
		return nil
	}
	return append([]*Job(nil), q.items...)
}

// Range 按入队顺序遍历直到 fn 返回 false。
func (q *jobQueue) Range(fn func(*Job) bool) {
	if q == nil {
		return
	}
	for _, item := range q.items {
		if !fn(item) {
			return
		}
	}
}

// RemoveFirst 删除第一个满足 match 的元素，保持其余元素顺序。
func (q *jobQueue) RemoveFirst(match func(*Job) bool) bool {
	if q == nil {
		return false
	}
	for i, item := range q.items {
		if !match(item) {
			continue
		}
		copy(q.items[i:], q.items[i+1:])
		q.items[len(q.items)-1] = nil
		q.items = q.items[:len(q.items)-1]
		return true
	}
	return false
}
