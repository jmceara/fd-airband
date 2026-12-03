package transcribe

import (
	"sync"
	"time"
)

// Job is a queued clip: an activity row with its recording.
type Job struct {
	ID      int64
	Channel string
	Path    string
	Queued  time.Time
	Manual  bool // asked for by the operator (POST transcribe/{id}): never dropped for age
}

// Queue is a bounded FIFO of jobs. When full, the oldest automatic job makes
// room; automatic jobs older than MaxAge are dropped when they come up. Both
// are counted. Safe for concurrent use.
type Queue struct {
	mu     sync.Mutex
	jobs   []Job
	max    int
	maxAge time.Duration
	ids    map[int64]bool

	droppedFull, droppedAge uint64
}

// NewQueue returns a queue of at most max jobs (default 64) whose automatic jobs expire after maxAge (default 6 h).
func NewQueue(max int, maxAge time.Duration) *Queue {
	if max <= 0 {
		max = 64
	}
	if maxAge <= 0 {
		maxAge = 6 * time.Hour
	}
	return &Queue{max: max, maxAge: maxAge, ids: map[int64]bool{}}
}

// SetMaxAge changes the expiry of automatic jobs (0 = 6 h).
func (q *Queue) SetMaxAge(d time.Duration) {
	if d <= 0 {
		d = 6 * time.Hour
	}
	q.mu.Lock()
	q.maxAge = d
	q.mu.Unlock()
}

// Push adds a job; a row already queued is not added twice (a manual request upgrades it). It returns the job's
// position (1 = next).
func (q *Queue) Push(j Job) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.ids[j.ID] {
		for i := range q.jobs {
			if q.jobs[i].ID == j.ID {
				q.jobs[i].Manual = q.jobs[i].Manual || j.Manual
				return i + 1
			}
		}
	}
	if len(q.jobs) >= q.max {
		drop := -1
		for i, x := range q.jobs {
			if !x.Manual {
				drop = i
				break
			}
		}
		if drop < 0 {
			if !j.Manual {
				q.droppedFull++
				return 0
			}
			drop = 0
		}
		delete(q.ids, q.jobs[drop].ID)
		q.jobs = append(q.jobs[:drop], q.jobs[drop+1:]...)
		q.droppedFull++
	}
	q.jobs = append(q.jobs, j)
	q.ids[j.ID] = true
	return len(q.jobs)
}

// Pop takes the next job, dropping the automatic ones that waited longer than MaxAge.
func (q *Queue) Pop(now time.Time) (Job, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.jobs) > 0 {
		j := q.jobs[0]
		q.jobs = q.jobs[1:]
		delete(q.ids, j.ID)
		if !j.Manual && now.Sub(j.Queued) > q.maxAge {
			q.droppedAge++
			continue
		}
		return j, true
	}
	return Job{}, false
}

// Requeue puts a job back at the head (the engine was unavailable).
func (q *Queue) Requeue(j Job) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.ids[j.ID] {
		return
	}
	q.jobs = append([]Job{j}, q.jobs...)
	q.ids[j.ID] = true
	if len(q.jobs) > q.max {
		last := q.jobs[len(q.jobs)-1]
		delete(q.ids, last.ID)
		q.jobs = q.jobs[:len(q.jobs)-1]
		q.droppedFull++
	}
}

// Len is the number of queued jobs.
func (q *Queue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.jobs)
}

// Dropped returns the jobs dropped because the queue was full and because they were too old.
func (q *Queue) Dropped() (full, age uint64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.droppedFull, q.droppedAge
}
