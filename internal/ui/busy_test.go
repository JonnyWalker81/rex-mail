package ui

import (
	"testing"
)

// steps is the busyStep commands in cmds.
func steps(cmds []Cmd) (out []After) {
	for _, cmd := range cmds {
		if later, ok := cmd.(After); ok {
			if _, step := later.Msg.(busyStep); step {
				out = append(out, later)
			}
		}
	}
	return out
}

func TestTheWaitForAPictureMovesAndEnds(t *testing.T) {
	m, _ := reading(t)
	m, cmds := apply(m, key('v'))
	raster := rasterOf(t, cmds)
	for range 100 {
		step := steps(cmds)
		if len(step) != 1 {
			t.Fatalf("%d steps are on their way", len(step))
		}
		// Whatever else happens in between asks for no second one.
		if _, other := apply(m, key('j')); len(steps(other)) != 0 {
			t.Fatal("a key speeds it up")
		}
		before := screen(m)
		m, cmds = apply(m, step[0].Msg)
		if screen(m) == before {
			t.Fatalf("nothing moves\n%s", before)
		}
	}
	step := steps(cmds)[0]
	m, cmds = apply(m, Rasterized{Request: raster, Bands: bands(4)})
	if len(steps(cmds)) != 0 {
		t.Error("it goes on with the picture there")
	}
	if m, cmds = apply(m, step.Msg); len(cmds) != 0 {
		t.Errorf("the last step asks for %#v", cmds)
	}
	// A step from before is not taken for one of a later wait.
	m, _ = apply(m, key('v'))
	if _, cmds = apply(m, step.Msg); len(steps(cmds)) != 0 {
		t.Error("an old step starts it again")
	}
}
