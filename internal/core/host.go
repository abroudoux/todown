package core

import (
	"time"

	"github.com/abroudoux/todown/internal/jobs"
)

// RecoverInterrupted puts back in the queue the films left "en traitement"
// by a host that stopped abruptly (crash, power cut): their conversion is
// redone by Run. Only the host calls it, when it starts and before Run: no
// other process converts films. It returns how many were put back.
func (c *Core) RecoverInterrupted() (int, error) {
	n := 0
	err := jobs.Update(func(l []jobs.Job) ([]jobs.Job, error) {
		for i := range l {
			if l[i].State == jobs.Running {
				l[i].State, l[i].Updated = jobs.Pending, time.Now()
				n++
			}
		}
		return l, nil
	})
	return n, err
}

// Busy reports whether a followed film still needs the host: being
// downloaded, converted or removed. A film waiting for the subtitle quota
// and a film left to Transmission (see transmissionHint) do not count: the
// host may stop meanwhile.
func (c *Core) Busy() bool {
	list, err := jobs.List()
	if err != nil {
		return true // unreadable queue: better stay
	}
	now := time.Now()
	for _, j := range list {
		switch j.State {
		case jobs.Running, jobs.Removing:
			return true
		case jobs.Pending:
			if now.Before(j.RetryAt) || (j.Source == "" && j.Error == transmissionHint) {
				continue
			}
			return true
		}
	}
	return false
}

// Retry puts the failed films back in the queue. It returns how many.
func (c *Core) Retry() (int, error) {
	n := 0
	err := jobs.Update(func(l []jobs.Job) ([]jobs.Job, error) {
		for i := range l {
			if l[i].State == jobs.Failed {
				l[i].State, l[i].Error, l[i].Updated = jobs.Pending, "", time.Now()
				n++
			}
		}
		return l, nil
	})
	if n > 0 {
		c.wake()
	}
	return n, err
}
