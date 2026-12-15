package audio

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestCoreAudioPlayback(t *testing.T) {
	ds, err := Devices()
	if err != nil {
		t.Fatal(err)
	}
	d, err := Select(ds, "")
	if err != nil {
		t.Skip("no default Core Audio output")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	ring := NewRing(30, &Levels{})
	ring.Push(make([]int16, Rate/50*Channels))
	var started bool
	err = Play(ctx, d, ring, func(string) {
		started = true
		cancel()
	})
	if !started || !errors.Is(err, context.Canceled) {
		t.Fatalf("Core Audio playback started=%v: %v", started, err)
	}
}
