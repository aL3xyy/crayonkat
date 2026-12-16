package scheduler

import "time"

// entry is a monitor waiting for its next run. The monitor itself gets added
// with the scheduler loop, the first code that reads it.
type entry struct {
	next time.Time
}

// queue is a min-heap of entries, soonest next run first. Use it through
// heap.Push and heap.Pop: its own Push and Pop only append and remove the
// last item, and container/heap keeps the order around them.
type queue []entry

func (q queue) Len() int { return len(q) }

// Less puts the sooner run first, which is what makes this a min-heap.
func (q queue) Less(i, j int) bool { return q[i].next.Before(q[j].next) }
func (q queue) Swap(i, j int)      { q[i], q[j] = q[j], q[i] }

func (q *queue) Push(x any) { *q = append(*q, x.(entry)) }

func (q *queue) Pop() any {
	old := *q
	n := len(old)
	e := old[n-1]
	// Clear the slot, so the array behind the slice doesn't hold on to
	// the old entry after it's gone.
	old[n-1] = entry{}
	*q = old[:n-1]
	return e
}
