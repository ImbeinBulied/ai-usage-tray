package main

import "time"

type refreshSchedule struct {
	due     [len(providers)]time.Time
	backoff [len(providers)]time.Duration
}

func providerInterval(i int) time.Duration {
	if providers[i].name == "Antigravity" {
		return 5 * time.Minute
	}
	return time.Minute
}

func (s *refreshSchedule) start(now time.Time, manual bool) refreshSelection {
	var selected refreshSelection
	for i := range providers {
		if manual || !now.Before(s.due[i]) {
			selected[i] = true
			s.due[i] = now.Add(providerInterval(i))
		}
	}
	return selected
}

func (s *refreshSchedule) finish(now time.Time, checked, succeeded refreshSelection) {
	for i := range providers {
		if !checked[i] {
			continue
		}
		if succeeded[i] {
			s.backoff[i] = 0
			s.due[i] = now.Add(providerInterval(i))
		} else {
			delay := 5 * time.Second
			if s.backoff[i] > 0 {
				delay = min(s.backoff[i]*2, providerInterval(i))
			}
			s.backoff[i] = delay
			s.due[i] = now.Add(delay)
		}
	}
}

func (s refreshSchedule) next() time.Time {
	next := s.due[0]
	for _, due := range s.due[1:] {
		if due.Before(next) {
			next = due
		}
	}
	return next
}

func (s refreshSchedule) nextFor(i int) time.Time {
	return s.due[i]
}
