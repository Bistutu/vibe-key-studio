package main

import (
	"encoding/hex"
	"encoding/json"
	"flag"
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

type probeReplyJSON struct {
	Name    string `json:"name"`
	Group   string `json:"group"`
	Op      string `json:"op"`
	Replied bool   `json:"replied"`
	RawHex  string `json:"rawHex,omitempty"`
	Parsed  string `json:"parsed,omitempty"`
	Error   string `json:"error,omitempty"`
}

type probeOutputJSON struct {
	Access     au05.AccessStatus    `json:"access"`
	Interfaces []au05.HIDDeviceInfo `json:"interfaces"`
	Connected  bool                 `json:"connected"`
	Error      string               `json:"error,omitempty"`
	Results    []probeReplyJSON     `json:"results,omitempty"`
}

// 严格只读查询列表（仅使用 acc=0x01，绝不下发任何写指令）。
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

// main 解析命令行参数，执行只读硬件探测并按指定格式输出结果与退出码。
func main() {
	// Step 1: 解析 --json 与 --timeout 参数并执行探测。
	jsonMode := flag.Bool("json", false, "output machine-readable JSON")
	timeout := flag.Duration("timeout", 2*time.Second, "device connect timeout")
	flag.Parse()

	// Step 2: 输出 JSON 或错误摘要，并在所有 defer 完成后退出进程。
	out, code := run(*jsonMode, *timeout)
	if *jsonMode {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(out)
	} else if out.Error != "" {
		fmt.Fprintln(os.Stderr, out.Error)
	}
	os.Exit(code)
}

// run 枚举 Ulanzi HID 接口、连接 AU05 接口 3 并执行全量只读查询，确保退出前释放 HID 句柄。
func run(jsonMode bool, timeout time.Duration) (probeOutputJSON, int) {
	// Step 1: 采集输入监控权限与匹配 VID=0xFFF1 的 HID 接口摘要。
	access := au05.CheckHIDAccess()
	devs, enumErr := au05.ListMatchingHIDDevices(au05.VendorID)
	if devs == nil {
		devs = []au05.HIDDeviceInfo{}
	}
	out := probeOutputJSON{Access: access, Interfaces: devs}
	if !jsonMode {
		printInitialSummary(access, devs, enumErr)
	}

	// Step 2: 以非独占模式连接 AU05 厂商接口 3，并确保退出时 defer 关闭。
	tr, replies, mu, code, errMsg := connectProbeTransport(jsonMode, timeout)
	if tr != nil {
		defer tr.Close()
	}
	if code != 0 {
		out.Error = errMsg
		return out, code
	}

	// Step 3: 逐项下发只读查询并汇总原始十六进制与解析结果。
	out.Connected = true
	out.Results = executeReadOnlyQueries(tr, replies, mu, jsonMode)
	return out, 0
}

// printInitialSummary 在文本模式下打印 macOS 输入监控权限与发现的 Ulanzi HID 接口列表。
func printInitialSummary(access au05.AccessStatus, devs []au05.HIDDeviceInfo, enumErr error) {
	// Step 1: 打印权限检查结果与接口枚举信息。
	fmt.Printf("macOS Input Monitoring access: granted=%v status=%s\n", access.Granted, access.Status)
	if enumErr != nil {
		fmt.Printf("IOKit HID enumeration note: %v\n", enumErr)
		return
	}
	fmt.Printf("Detected Ulanzi HID interfaces (VID=0x%04X): %d\n", au05.VendorID, len(devs))
	for i, d := range devs {
		fmt.Printf("  [%d] VID=0x%04X PID=0x%04X UsagePage=0x%04X Usage=0x%04X Product=%q MaxIn=%d MaxOut=%d\n",
			i, d.VendorID, d.ProductID, d.PrimaryUsagePage, d.PrimaryUsage, d.Product, d.MaxInputReport, d.MaxOutputReport)
	}
}

// connectProbeTransport 启动非独占 IOKitTransport 并等待 AU05 厂商接口就绪。
func connectProbeTransport(jsonMode bool, timeout time.Duration) (*au05.IOKitTransport, map[au05.OpKey][au05.PlaintextSize]byte, *sync.Mutex, int, string) {
	// Step 1: 初始化只读传输层与回复接收回调（跳过接口 2 抓取以免干扰运行中应用）。
	tr := au05.NewIOKitTransport()
	tr.SkipInterface2Seize = true
	mu := &sync.Mutex{}
	replies := make(map[au05.OpKey][au05.PlaintextSize]byte)
	connCh := make(chan error, 1)
	var connOne sync.Once

	onReport := func(raw []byte) {
		var pt [au05.PlaintextSize]byte
		if err := au05.DecodeReportInto(&pt, raw); err != nil {
			if !jsonMode {
				fmt.Printf("  [rx err] %v (raw=%s)\n", err, hex.EncodeToString(raw))
			}
			return
		}
		f := au05.ParseFrame(pt)
		if f.IsReply && f.Cmd == au05.CmdDevice && f.Access == au05.AccessRead+0x10 {
			mu.Lock()
			replies[au05.OpKey{Group: f.Group, Op: f.Op}] = pt
			mu.Unlock()
		} else if !f.IsReply && !jsonMode {
			fmt.Printf("  [rx async] cmd=0x%02x sub=0x%02x pt[0:16]=%s\n", f.Cmd, f.NoticeSub, hex.EncodeToString(pt[:16]))
		}
	}
	onConn := func(connected bool, err error) {
		if err != nil {
			connOne.Do(func() { connCh <- err })
		} else if connected {
			connOne.Do(func() { connCh <- nil })
		}
	}

	// Step 2: 启动传输层并在指定超时内等待接口 3 就绪。
	if err := tr.Start(onReport, onConn); err != nil {
		return nil, nil, nil, 1, fmt.Sprintf("failed to start IOKit transport: %v", err)
	}
	select {
	case err := <-connCh:
		if err != nil {
			return tr, nil, nil, 2, fmt.Sprintf("AU05 device open error: %v", err)
		}
		if !jsonMode {
			fmt.Println("AU05 Vendor Interface (0xFFF1:0x00DD, UsagePage 0xFFFC) connected!")
		}
		return tr, replies, mu, 0, ""
	case <-time.After(timeout):
		return tr, nil, nil, 3, "timed out waiting for AU05 (0xFFF1:0x00DD, UsagePage 0xFFFC)"
	}
}

// executeReadOnlyQueries 逐条下发只读操作码并收集原始报文与解析摘要。
func executeReadOnlyQueries(tr *au05.IOKitTransport, replies map[au05.OpKey][au05.PlaintextSize]byte, mu *sync.Mutex, jsonMode bool) []probeReplyJSON {
	// Step 1: 依次加密并发送只读请求，等待最多 350ms 的对应回复。
	results := make([]probeReplyJSON, 0, len(readOnlyQueries))
	for _, q := range readOnlyQueries {
		entry := probeReplyJSON{
			Name:  q.name,
			Group: fmt.Sprintf("0x%02X", q.op.Group),
			Op:    fmt.Sprintf("0x%02X", q.op.Op),
		}
		req := au05.BuildReadOp(q.op)
		var enc [au05.ReportSize]byte
		au05.EncodeReportInto(&enc, &req)
		if err := tr.SendReport(enc); err != nil {
			entry.Error = err.Error()
			results = append(results, entry)
			if !jsonMode {
				fmt.Printf("%-26s -> SEND ERR: %v\n", q.name, err)
			}
			continue
		}

		// Step 2: 轮询回复表并记录十六进制载荷与可读解析结果。
		got, ok := waitForProbeReply(replies, mu, q.op, 350*time.Millisecond)
		if !ok {
			results = append(results, entry)
			if !jsonMode {
				fmt.Printf("%-26s -> (no reply within 350ms)\n", q.name)
			}
			continue
		}
		entry.Replied = true
		entry.RawHex = hex.EncodeToString(got[:20])
		entry.Parsed = summarize(q.op, got)
		results = append(results, entry)
		if !jsonMode {
			fmt.Printf("%-26s -> pt[0:20]=%s  %s\n", q.name, entry.RawHex, entry.Parsed)
		}
	}
	return results
}

// waitForProbeReply 在超时窗口内轮询回复映射表直至收到指定操作码的回复。
func waitForProbeReply(replies map[au05.OpKey][au05.PlaintextSize]byte, mu *sync.Mutex, op au05.OpKey, window time.Duration) ([au05.PlaintextSize]byte, bool) {
	// Step 1: 按 15ms 步长轮询回复表直到命中或超时。
	deadline := time.Now().Add(window)
	for time.Now().Before(deadline) {
		mu.Lock()
		got, ok := replies[op]
		mu.Unlock()
		if ok {
			return got, true
		}
		time.Sleep(15 * time.Millisecond)
	}
	return [au05.PlaintextSize]byte{}, false
}

// summarize 将只读查询的明文回复帧格式化为人类可读的诊断摘要。
func summarize(op au05.OpKey, pt [au05.PlaintextSize]byte) string {
	// Step 1: 按操作码调用对应协议解析器并格式化关键字段。
	switch op {
	case au05.OpDeviceOnline:
		on, _ := au05.ParseDeviceOnline(pt)
		return fmt.Sprintf("online=%v", on)
	case au05.OpBattery:
		r, ok := au05.ParseBatteryReading(pt)
		return fmt.Sprintf("battery=%d%% voltage=%dmV charging=%v (ok=%v, raw[4:8]=%x)", r.Percent, r.VoltageMV, r.Charging, ok, pt[4:8])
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
