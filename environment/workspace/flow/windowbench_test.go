package flow

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math/rand"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Evaluation harness for the SlidingWindow optimization task.
//
// FIXED FILE - candidates must not modify it.
//
// The harness drives the window exactly like the upstream operator does, but
// without wall-clock timers: before every slide tick it hands the tick's
// arrivals to the window and then calls dispatchWindow(). Only the dispatch
// work is inside the measured region, the digest is computed afterwards.
//
// The digest of the emitted windows is order independent, because the
// specification does not fix the order of elements that share the same event
// time. The event times inside a window must still be non-decreasing, which
// is checked separately.

type WBEvent struct {
	TS  int64
	Key int32
	Val int64
}

const (
	WBWindowSize = 120 * time.Second
	WBSlide      = 5 * time.Second
	WBSpan       = 300 * time.Second
	WBN          = 600000
	WBSeed       = 14263
	WBPerTick    = WBN / 60
	// WBLatePct is the share of arrivals that carry the event time of one of
	// the previous two ticks.
	WBLatePct = 20
	// WBSkew is the ratio between the producer clock and the window trigger.
	// A producer that runs ahead of the trigger keeps a growing backlog inside
	// the window, which is the situation the upstream implementation handles
	// worst.
	WBSkew = 2.0
)

// WBGenerate builds the fixed benchmark workload: 60 ticks of WBPerTick
// arrivals. The producer clock runs at nominal speed; WBLatePct of the
// arrivals carry the event time of the previous tick and every tick is
// shuffled, so the arrival order is unrelated to the event time.
func WBGenerate(n int, seed int64) []WBEvent {
	r := rand.New(rand.NewSource(seed))
	ticks := 60
	perTick := n / ticks
	evs := make([]WBEvent, 0, n)
	step := int64(WBSlide) / int64(perTick)
	for m := 0; m < ticks; m++ {
		base := int64(float64(m) * WBSkew * float64(WBSlide))
		batch := make([]WBEvent, perTick)
		for i := range batch {
			ts := base + int64(i)*step
			if m > 0 && r.Intn(100) < WBLatePct {
				back := 1
				if m > 1 && r.Intn(2) == 0 {
					back = 2
				}
				ts = base - int64(back)*int64(WBSlide) + int64(i)*step
			}
			batch[i] = WBEvent{
				TS:  ts,
				Key: int32(i % 97),
				Val: int64(m*perTick+i) * 2654435761 % 1000003,
			}
		}
		r.Shuffle(perTick, func(i, j int) { batch[i], batch[j] = batch[j], batch[i] })
		evs = append(evs, batch...)
	}
	return evs
}

// wbTickBuckets groups the arrivals by the tick in which they are delivered.
func wbTickBuckets(evs []WBEvent, perTick int) [][]WBEvent {
	ticks := len(evs) / perTick
	buckets := make([][]WBEvent, ticks)
	for i, e := range evs {
		buckets[i/perTick] = append(buckets[i/perTick], e)
	}
	return buckets
}

type WBStats struct {
	N          int     `json:"n"`
	WallNs     int64   `json:"wall_ns"`
	DispatchNs int64   `json:"dispatch_ns"`
	AllocBytes uint64  `json:"alloc_bytes"`
	P99Ns      int64   `json:"p99_ns"`
	MedianNs   int64   `json:"median_ns"`
	MaxTickNs  int64   `json:"max_tick_ns"`
	Ticks      int     `json:"ticks"`
	Windows    int     `json:"windows"`
	Events     int     `json:"events"`
	OutOfOrder int     `json:"out_of_order"`
	Digest     string  `json:"digest"`
	TickNs     []int64 `json:"tick_ns,omitempty"`
}

// mixEvent hashes one event into a 64 bit value. The sum over a window is
// order independent, so the digest does not depend on the order of elements
// that share the same event time.
func mixEvent(e WBEvent) uint64 {
	h := uint64(1469598103934665603)
	for _, b := range []byte{
		byte(e.TS), byte(e.TS >> 8), byte(e.TS >> 16), byte(e.TS >> 24),
		byte(e.TS >> 32), byte(e.TS >> 40), byte(e.TS >> 48), byte(e.TS >> 56),
		byte(e.Key), byte(e.Key >> 8), byte(e.Key >> 16), byte(e.Key >> 24),
		byte(e.Val), byte(e.Val >> 8), byte(e.Val >> 16), byte(e.Val >> 24),
		byte(e.Val >> 32), byte(e.Val >> 40), byte(e.Val >> 48), byte(e.Val >> 56),
	} {
		h ^= uint64(b)
		h *= 1099511628211
	}
	return h
}

// WBRunWith drives the window over evs for the given configuration.
func WBRunWith(evs []WBEvent, windowSize, slide, span time.Duration) WBStats {
	if len(evs) == 0 {
		return WBStats{}
	}
	st := wbDrive(evs, windowSize, slide, WBPerTick,
		func(e WBEvent) time.Time { return time.Unix(0, e.TS) },
		time.Unix(0, evs[0].TS))
	return st
}

// wbDrive drives an already constructed workload through the window. The
// event time of every event and the lower boundary of the first window are
// supplied by the caller, so the same driver also covers clock ranges in
// which a Unix nanosecond timestamp does not fit into an int64.
func wbDrive(
	evs []WBEvent,
	windowSize, slide time.Duration,
	perTick int,
	extract func(WBEvent) time.Time,
	start time.Time,
) WBStats {
	sw := NewSlidingWindowWithOpts[WBEvent](windowSize, slide, SlidingWindowOpts[WBEvent]{
		EventTimeExtractor: extract,
		EmitPartialWindow:  true,
	})
	if len(evs) == 0 {
		return WBStats{}
	}
	buckets := wbTickBuckets(evs, perTick)
	sw.lowerBoundary = start

	var mu sync.Mutex
	collected := make([][]WBEvent, 0, len(buckets))
	done := make(chan struct{})
	go func() {
		defer close(done)
		for w := range sw.out {
			ws := w.([]WBEvent)
			mu.Lock()
			collected = append(collected, ws)
			mu.Unlock()
		}
	}()

	durs := make([]int64, 0, len(buckets))
	runtime.GC()
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	t0 := time.Now()
	for i := range buckets {
		for _, e := range buckets[i] {
			// the upstream operator discards events that are older than the
			// current lower boundary, the harness applies the same rule
			et := extract(e)
			if et.Before(sw.lowerBoundary) {
				continue
			}
			sw.queue = append(sw.queue, timedElement[WBEvent]{element: e, eventTime: et})
		}
		d0 := time.Now()
		sw.dispatchWindow()
		durs = append(durs, int64(time.Since(d0)))
	}
	wall := time.Since(t0)
	runtime.ReadMemStats(&m1)

	close(sw.in) // stop the stream goroutine; no element was ever sent through it
	<-done

	mu.Lock()
	windows := len(collected)
	events := 0
	outOfOrder := 0
	h := sha256.New()
	var buf [16]byte
	for _, w := range collected {
		events += len(w)
		var mix uint64
		var lastTs int64
		for i, e := range w {
			mix += mixEvent(e)
			if i > 0 && e.TS < lastTs {
				outOfOrder++
			}
			lastTs = e.TS
		}
		binary.LittleEndian.PutUint64(buf[0:8], uint64(len(w)))
		h.Write(buf[0:8])
		binary.LittleEndian.PutUint64(buf[8:16], mix)
		h.Write(buf[8:16])
	}
	digest := hex.EncodeToString(h.Sum(nil))
	mu.Unlock()

	var dispatchNs int64
	for _, d := range durs {
		dispatchNs += d
	}

	sorted := append([]int64(nil), durs...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	p99 := sorted[len(sorted)-1]
	if len(sorted) >= 100 {
		p99 = sorted[int(float64(len(sorted))*0.99)-1]
	}
	return WBStats{
		N:          len(evs),
		WallNs:     wall.Nanoseconds(),
		DispatchNs: dispatchNs,
		AllocBytes: m1.TotalAlloc - m0.TotalAlloc,
		P99Ns:      p99,
		MedianNs:   sorted[len(sorted)/2],
		MaxTickNs:  sorted[len(sorted)-1],
		Ticks:      len(buckets),
		Windows:    windows,
		Events:     events,
		OutOfOrder: outOfOrder,
		Digest:     digest,
		TickNs:     durs,
	}
}

// WBRun is the fixed 600k-event, 60-tick benchmark used for scoring.
func WBRun(evs []WBEvent) WBStats {
	return WBRunWith(evs, WBWindowSize, WBSlide, WBSpan)
}

// wbRunWrap drives the window across the point where a Unix nanosecond
// timestamp overflows an int64 (2262-04-11T23:47:16Z). The event times are
// ordinary time.Time values; an implementation that orders elements by a
// wrapped int64 nanosecond key instead of the time.Time ordering gets the
// window contents wrong here.
func wbRunWrap(seed int64) WBStats {
	const wrapN = 60000
	base := time.Date(2262, 4, 11, 23, 42, 0, 0, time.UTC)
	evs := WBGenerate(wrapN, seed)
	return wbDrive(evs, WBWindowSize, WBSlide, wrapN/60,
		func(e WBEvent) time.Time { return base.Add(time.Duration(e.TS)) },
		base)
}

// TestWindowDigest runs the window over several workloads and prints one digest
// line per seed. The digest of one seed covers the benchmark workload and the
// wrap workload. The verifier uses it to compare a candidate against the
// pristine baseline, including seeds that are not part of the public
// benchmark.
func TestWindowDigest(t *testing.T) {
	seeds := os.Getenv("WB_SEEDS")
	if seeds == "" {
		seeds = strconv.Itoa(WBSeed)
	}
	for _, part := range strings.Split(seeds, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		seed, err := strconv.Atoi(part)
		if err != nil {
			t.Fatalf("bad seed %q: %v", part, err)
		}
		evs := WBGenerate(WBN, int64(seed))
		st := WBRun(evs)
		wr := wbRunWrap(int64(seed))
		sum := sha256.New()
		sum.Write([]byte(st.Digest + ":" + wr.Digest))
		digest := hex.EncodeToString(sum.Sum(nil))
		t.Logf("DIGEST seed=%d windows=%d events=%d ooo=%d digest=%s",
			seed, st.Windows+wr.Windows, st.Events+wr.Events, st.OutOfOrder+wr.OutOfOrder, digest)
	}
}

func TestWindowBench(t *testing.T) {
	evs := WBGenerate(WBN, WBSeed)
	st := WBRun(evs)
	if out := os.Getenv("WINDOWBENCH_OUT"); out != "" {
		b, err := json.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(out, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("WINDOWBENCH wall_ns=%d dispatch_ns=%d alloc_bytes=%d p99_ns=%d median_ns=%d windows=%d events=%d ooo=%d digest=%s",
		st.WallNs, st.DispatchNs, st.AllocBytes, st.P99Ns, st.MedianNs, st.Windows, st.Events, st.OutOfOrder, st.Digest)
}
