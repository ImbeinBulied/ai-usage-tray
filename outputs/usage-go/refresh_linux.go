package main

import "time"

type refreshSchedule [len(providers)]time.Time

func (s *refreshSchedule) start(now time.Time, manual bool) refreshSelection {
	var selected refreshSelection
	for i, provider := range providers {
		if manual || !now.Before(s[i]) {
			selected[i] = true
			interval := time.Minute
			if provider.name == "Antigravity" {
				interval = 5 * time.Minute
			}
			s[i] = now.Add(interval)
		}
	}
	return selected
}

func (s refreshSchedule) next() time.Time {
	next := s[0]
	for _, due := range s[1:] {
		if due.Before(next) {
			next = due
		}
	}
	return next
}
