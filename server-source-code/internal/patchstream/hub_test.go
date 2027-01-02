package patchstream

import (
	"strings"
	"testing"
	"testing/synctest"
)

func TestAStalledViewHoldsALimitedAmount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := NewHub()
		stalled, leaveStalled := h.Subscribe("run")
		reading, leaveReading := h.Subscribe("run")
		var got int
		done := make(chan struct{})
		go func() {
			defer close(done)
			for ev := range reading {
				got += len(ev.Chunk)
				if ev.Type == EventDone {
					return
				}
			}
		}()
		piece := strings.Repeat("<", 1<<20)
		for range 50 {
			h.Publish(Event{Type: EventChunk, PatchRunID: "run", Chunk: piece})
			synctest.Wait()
		}
		h.Publish(Event{Type: EventDone, PatchRunID: "run"})
		<-done
		if got != 50<<20 {
			t.Errorf("a view that reads got %d MiB of 50", got>>20)
		}
		var held, events int
		var last EventType
		for last != EventDone {
			ev := <-stalled
			held, events, last = held+len(ev.Chunk), events+1, ev.Type
		}
		if held > MaxWaitingBytes+1<<20 || held < MaxWaitingBytes {
			t.Errorf("a stalled view held %d MiB, want at most 4 and the piece on its way", held>>20)
		}
		if events != held>>20+1 {
			t.Errorf("%d events for %d MiB", events, held>>20)
		}
		for range 2 * maxWaitingEvents {
			h.Publish(Event{Type: EventChunk, PatchRunID: "run", Chunk: "x"})
		}
		leaveReading()
		leaveStalled()
		synctest.Wait()
		if h.HasSubscribers("run") {
			t.Error("a view that left is still subscribed")
		}
		if _, ok := <-stalled; ok {
			t.Error("the channel is open after leaving")
		}
	})
}
