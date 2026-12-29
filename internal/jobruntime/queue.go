package jobruntime

// Queue 是任务待执行队列的纯数据结构，不负责加锁、认领或执行。
// 调用方持有自己的调度锁，并用 Items/Range 读取逻辑视图、Replace 提交裁剪结果。
type Queue[T any] struct {
	items []T
}

func NewQueue[T any]() *Queue[T] {
	return &Queue[T]{}
}

func (q *Queue[T]) Len() int {
	if q == nil {
		return 0
	}
	return len(q.items)
}

func (q *Queue[T]) Append(v T) {
	q.items = append(q.items, v)
}

// Replace 用给定顺序替换队列内容，并复制入参，避免调用方后续修改切片影响队列。
func (q *Queue[T]) Replace(items []T) {
	q.items = append(q.items[:0], items...)
}

// Items 返回队列当前元素的副本；调用方修改副本不会改变队列。
func (q *Queue[T]) Items() []T {
	if q == nil || len(q.items) == 0 {
		return nil
	}
	return append([]T(nil), q.items...)
}

// Range 按入队顺序遍历直到 fn 返回 false。
func (q *Queue[T]) Range(fn func(T) bool) {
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
func (q *Queue[T]) RemoveFirst(match func(T) bool) bool {
	if q == nil {
		return false
	}
	for i, item := range q.items {
		if match(item) {
			copy(q.items[i:], q.items[i+1:])
			var zero T
			q.items[len(q.items)-1] = zero
			q.items = q.items[:len(q.items)-1]
			return true
		}
	}
	return false
}
