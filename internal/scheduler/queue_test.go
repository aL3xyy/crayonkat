package scheduler

import (
	"container/heap"
	"slices"
	"testing"
	"time"
)

func TestQueue(t *testing.T) {
	base := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)

	// Times are seconds after base, so the rows stay easy to read.
	tests := []struct {
		name string
		push []int
		want []int
	}{
		{"already sorted", []int{10, 20, 30}, []int{10, 20, 30}},
		{"reversed", []int{30, 20, 10}, []int{10, 20, 30}},
		{"mixed", []int{20, 50, 10, 40, 30}, []int{10, 20, 30, 40, 50}},
		{"one item", []int{10}, []int{10}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var q queue
			for _, s := range tt.push {
				heap.Push(&q, entry{next: base.Add(time.Duration(s) * time.Second)})
			}
			var got []int
			for q.Len() > 0 {
				e := heap.Pop(&q).(entry)
				got = append(got, int(e.next.Sub(base)/time.Second))
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("pop order = %v, want %v", got, tt.want)
			}
		})
	}
}
