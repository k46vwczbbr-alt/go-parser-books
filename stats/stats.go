package stats

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

type ParserStats struct {
	mu              sync.Mutex
	TotalCategories int
	TotalRecipes    int
	FailedTasks     int
	SuccessfulTasks int
	TaskDurations   []time.Duration
}

func NewParserStats() *ParserStats {
	return &ParserStats{}
}

func (ps *ParserStats) AddCategory() {
	ps.mu.Lock()
	ps.TotalCategories++
	ps.mu.Unlock()
}

func (ps *ParserStats) AddRecipe() {
	ps.mu.Lock()
	ps.TotalRecipes++
	ps.mu.Unlock()
}

func (ps *ParserStats) AddFailedTask() {
	ps.mu.Lock()
	ps.FailedTasks++
	ps.mu.Unlock()
}

func (ps *ParserStats) AddSuccessfulTask(duration time.Duration) {
	ps.mu.Lock()
	ps.SuccessfulTasks++
	ps.TaskDurations = append(ps.TaskDurations, duration)
	ps.mu.Unlock()
}

// Summary возвращает агрегаты по времени задач и общий итог.
func (ps *ParserStats) Summary() string {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	var b strings.Builder
	fmt.Fprintf(&b, "categories=%d recipes=%d successful=%d failed=%d",
		ps.TotalCategories, ps.TotalRecipes, ps.SuccessfulTasks, ps.FailedTasks)

	if n := len(ps.TaskDurations); n > 0 {
		var total time.Duration
		min, max := ps.TaskDurations[0], ps.TaskDurations[0]
		for _, d := range ps.TaskDurations {
			total += d
			if d < min {
				min = d
			}
			if d > max {
				max = d
			}
		}
		fmt.Fprintf(&b, " task_time: avg=%v min=%v max=%v",
			total/time.Duration(n), min, max)
	}
	return b.String()
}
