//go:build darwin

package au05

import (
	"sync"
	"testing"
	"time"
)

func TestIOKitTransportDisconnectedBackoffDoesNotSpin(t *testing.T) {
	tr := NewIOKitTransport()
	if err := tr.Start(func([]byte) {}, func(bool, error) {}); err != nil {
		t.Fatalf("Start() error: %v", err)
	}
	if tr.IsConnected() {
		_ = tr.Close()
		t.Skip("physical AU05 dongle is connected; disconnected backoff test skipped")
	}

	// Wait 300ms (< 500ms first backoff). With the old CFRunLoopRunInMode bug this spun
	// thousands of times; with the Go timer + stopCh fix it must stay at 1 scan (the initial scan).
	time.Sleep(300 * time.Millisecond)
	scans := tr.scanCount.Load()
	if scans > 2 {
		_ = tr.Close()
		t.Fatalf("IOKitTransport busy-spun while disconnected: %d scans in 300ms (want <= 2)", scans)
	}

	closeStart := time.Now()
	if err := tr.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
	if elapsed := time.Since(closeStart); elapsed > 150*time.Millisecond {
		t.Fatalf("Close() took %v; expected instant stopCh wakeup (<150ms)", elapsed)
	}
}

func TestIOKitTransportConcurrentSendAndClose(t *testing.T) {
	tr := NewIOKitTransport()
	if err := tr.Start(func([]byte) {}, func(bool, error) {}); err != nil {
		t.Fatalf("Start() error: %v", err)
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		var rep [ReportSize]byte
		rep[0] = VendorReportID
		for i := 0; i < 50; i++ {
			_ = tr.SendReport(rep)
		}
	}()
	go func() {
		defer wg.Done()
		time.Sleep(5 * time.Millisecond)
		_ = tr.Close()
	}()
	wg.Wait()
}

func TestIOKitTransportEnqueueEventEvictsOldestPreservesConnAndNewest(t *testing.T) {
	tr := &IOKitTransport{
		dispatchCh: make(chan hidDispatchEvent, 4),
		stopCh:     make(chan struct{}),
	}

	// Fill buffer with 4 reports [0, 1, 2, 3].
	for i := byte(0); i < 4; i++ {
		tr.enqueueEvent(hidDispatchEvent{kind: hidEventReport, report: []byte{i}})
	}
	// Enqueue an unplug connection event -> must evict oldest report (0), never drop unplug!
	tr.enqueueEvent(hidDispatchEvent{kind: hidEventConn, connected: false})
	// Enqueue a newest GestureUp report -> must evict next oldest report (1), preserving conn and newest!
	tr.enqueueEvent(hidDispatchEvent{kind: hidEventReport, report: []byte{99}})

	var (
		sawUnplug bool
		sawNewest bool
		sawOldest bool
	)
	close(tr.dispatchCh)
	for ev := range tr.dispatchCh {
		switch ev.kind {
		case hidEventConn:
			if !ev.connected {
				sawUnplug = true
			}
		case hidEventReport:
			if len(ev.report) == 1 && ev.report[0] == 99 {
				sawNewest = true
			}
			if len(ev.report) == 1 && ev.report[0] == 0 {
				sawOldest = true
			}
		}
	}
	if !sawUnplug || !sawNewest || sawOldest {
		t.Fatalf("eviction failed: sawUnplug=%v sawNewest=%v sawOldest=%v (want true, true, false)", sawUnplug, sawNewest, sawOldest)
	}
}
