package main

import (
	"encoding/hex"
	"fmt"
	"os"
	"sync"
	"time"

	"vibe-key-studio/internal/au05"
)

type probeQuery struct {
	name string
	op   au05.OpKey
}

// Strictly read-only queries (acc=0x01) — never sends any write commands.
var readOnlyQueries = []probeQuery{
	{"DeviceOnline (03/0A)", au05.OpDeviceOnline},
	{"Battery (01/02)", au05.OpBattery},
	{"Charging (08/02)", au05.OpCharging},
	{"FirmwareVersion (04/04)", au05.OpFirmwareVersion},
	{"HardwareVersion (01/41)", au05.OpHardwareVersion},
	{"DeviceSN (01/0B)", au05.OpDeviceSN},
	{"DongleSN (02/81)", au05.OpDongleSN},
	{"DongleVersion (02/03)", au05.OpDongleVersion},
	{"StandbyState (01/0D)", au05.OpStandbyState},
	{"StandbyTime (01/2C)", au05.OpStandbyTime},
	{"SleepTime (01/42)", au05.OpSleepTime},
	{"MicSwitch (01/2A)", au05.OpMicSwitch},
	{"KnobSwitch (01/34)", au05.OpKnobSwitch},
	{"MicNoiseReduction (01/90)", au05.OpMicNoiseReduction},
	{"IndicatorLED (0B/88)", au05.OpIndicatorLED},
	{"Brightness (06/20)", au05.OpBrightness},
	{"HooksMode (0B/89)", au05.OpHooksMode},
}

func main() {
	access := au05.CheckHIDAccess()
	fmt.Printf("macOS Input Monitoring access: granted=%v status=%s\n", access.Granted, access.Status)

	devs, err := au05.ListMatchingHIDDevices(au05.VendorID)
	if err != nil {
		fmt.Printf("IOKit HID enumeration note: %v\n", err)
	} else {
		fmt.Printf("Detected Ulanzi HID interfaces (VID=0x%04X): %d\n", au05.VendorID, len(devs))
		for i, d := range devs {
			fmt.Printf("  [%d] VID=0x%04X PID=0x%04X UsagePage=0x%04X Usage=0x%04X Product=%q MaxIn=%d MaxOut=%d\n",
				i, d.VendorID, d.ProductID, d.PrimaryUsagePage, d.PrimaryUsage, d.Product, d.MaxInputReport, d.MaxOutputReport)
		}
	}

	tr := au05.NewIOKitTransport()

	var (
		mu      sync.Mutex
		replies = make(map[au05.OpKey][au05.PlaintextSize]byte)
		connCh  = make(chan error, 1)
		connOne sync.Once
	)

	onReport := func(raw []byte) {
		pt, err := au05.DecodeReport(raw)
		if err != nil {
			fmt.Printf("  [rx err] %v (raw=%s)\n", err, hex.EncodeToString(raw))
			return
		}
		f := au05.ParseFrame(pt)
		if f.IsReply {
			mu.Lock()
			replies[au05.OpKey{Group: f.Group, Op: f.Op}] = pt
			mu.Unlock()
		} else {
			fmt.Printf("  [rx async] cmd=0x%02x sub=0x%02x pt[0:16]=%s\n", f.Cmd, f.NoticeSub, hex.EncodeToString(pt[:16]))
		}
	}

	onConn := func(connected bool, err error) {
		if err != nil {
			connOne.Do(func() { connCh <- err })
			return
		}
		if connected {
			connOne.Do(func() { connCh <- nil })
		}
	}

	if err := tr.Start(onReport, onConn); err != nil {
		fmt.Fprintf(os.Stderr, "failed to start IOKit transport: %v\n", err)
		os.Exit(1)
	}
	defer tr.Close()

	select {
	case err := <-connCh:
		if err != nil {
			fmt.Fprintf(os.Stderr, "AU05 device open error: %v\n", err)
			os.Exit(2)
		}
		fmt.Println("AU05 Vendor Interface (0xFFF1:0x00DD, UsagePage 0xFFFC) connected!")
	case <-time.After(2 * time.Second):
		fmt.Fprintln(os.Stderr, "timed out waiting for AU05 (0xFFF1:0x00DD, UsagePage 0xFFFC)")
		os.Exit(3)
	}

	for _, q := range readOnlyQueries {
		req := au05.BuildReadOp(q.op)
		enc := au05.EncodeReport(req[:])
		if err := tr.SendReport(enc); err != nil {
			fmt.Printf("%-26s -> SEND ERR: %v\n", q.name, err)
			continue
		}
		deadline := time.Now().Add(350 * time.Millisecond)
		var (
			got [au05.PlaintextSize]byte
			ok  bool
		)
		for time.Now().Before(deadline) {
			mu.Lock()
			got, ok = replies[q.op]
			mu.Unlock()
			if ok {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if !ok {
			fmt.Printf("%-26s -> (no reply within 350ms)\n", q.name)
			continue
		}
		parsed := summarize(q.op, got)
		fmt.Printf("%-26s -> pt[0:20]=%s  %s\n", q.name, hex.EncodeToString(got[:20]), parsed)
	}
}

func summarize(op au05.OpKey, pt [au05.PlaintextSize]byte) string {
	switch op {
	case au05.OpDeviceOnline:
		on, _ := au05.ParseDeviceOnline(pt)
		return fmt.Sprintf("online=%v", on)
	case au05.OpBattery:
		pct, ok := au05.ParseBatteryReply(pt)
		return fmt.Sprintf("battery=%d%% (ok=%v, raw[4:8]=%x)", pct, ok, pt[4:8])
	case au05.OpCharging:
		ch, ok := au05.ParseChargingReply(pt)
		return fmt.Sprintf("charging=%v (ok=%v, raw[4:8]=%x)", ch, ok, pt[4:8])
	case au05.OpFirmwareVersion, au05.OpHardwareVersion, au05.OpDongleVersion:
		return fmt.Sprintf("ver=%q", au05.ParseVersionReply(pt))
	case au05.OpDeviceSN, au05.OpDongleSN:
		return fmt.Sprintf("sn=%q", au05.ParseASCIIPayload(pt))
	case au05.OpStandbyTime, au05.OpSleepTime:
		return fmt.Sprintf("sec=%d", au05.ParseU32LEPayload(pt))
	default:
		return fmt.Sprintf("payload[4:12]=%x", pt[4:12])
	}
}
