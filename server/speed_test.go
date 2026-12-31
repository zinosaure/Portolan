package main

import "testing"

func TestSpeedIsSmoothed(t *testing.T) {
	r := &record{}
	r.measured(1000)

	if r.speed.Load() != 1000 {
		t.Fatal("the first second counts whole")
	}
	r.measured(0)

	if got := r.speed.Load(); got != 900 {
		t.Fatal(got)
	}
}
