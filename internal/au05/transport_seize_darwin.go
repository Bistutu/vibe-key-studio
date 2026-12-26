//go:build darwin

package au05

import (
	"errors"
	"fmt"
)

// CheckHIDAccess 通过 macOS IOHIDCheckAccess 查询输入监控权限状态。
func CheckHIDAccess() AccessStatus {
	// Step 1: 加载 IOKit 符号并查询 kIOHIDRequestTypeListenEvent 授权结果。
	api, err := getDarwinHIDAPI()
	if err != nil || api.ioHIDCheckAccess == nil {
		return AccessStatus{Granted: false, Status: "unknown"}
	}
	switch api.ioHIDCheckAccess(kIOHIDRequestTypeListenEvent) {
	case kIOHIDAccessTypeGranted:
		return AccessStatus{Granted: true, Status: "granted"}
	case kIOHIDAccessTypeDenied:
		return AccessStatus{Granted: false, Status: "denied"}
	default:
		return AccessStatus{Granted: false, Status: "unknown"}
	}
}

// RequestHIDAccess 通过 macOS IOHIDRequestAccess 弹出输入监控权限申请。
func RequestHIDAccess() bool {
	api, err := getDarwinHIDAPI()
	if err != nil || api.ioHIDRequestAccess == nil {
		return false
	}
	return api.ioHIDRequestAccess(kIOHIDRequestTypeListenEvent)
}

// cfString 将 Go 字符串转换为需调用方 CFRelease 的 CFStringRef。
func cfString(api *darwinHIDAPI, s string) uintptr {
	b := append([]byte(s), 0)
	return api.cfStringCreateWithCString(0, &b[0], kCFStringEncodingUTF8)
}

// getDeviceInt32Prop 安全读取 IOHIDDevice 的整型属性并校验 CFNumber 类型。
func getDeviceInt32Prop(api *darwinHIDAPI, dev uintptr, keyName string) (int32, bool) {
	// Step 1: 构造属性名 CFString 并在返回时保证释放。
	k := cfString(api, keyName)
	if k == 0 {
		return 0, false
	}
	defer api.cfRelease(k)

	// Step 2: 读取属性值、校验 CFNumber 类型并解包为 int32。
	val := api.ioHIDDeviceGetProperty(dev, k)
	if val == 0 || api.cfGetTypeID(val) != api.cfNumberGetTypeID() {
		return 0, false
	}
	var out int32
	if !api.cfNumberGetValue(val, kCFNumberSInt32Type, &out) {
		return 0, false
	}
	return out, true
}

// getDeviceStringProp 安全读取 IOHIDDevice 的字符串属性并转为 Go string。
func getDeviceStringProp(api *darwinHIDAPI, dev uintptr, keyName string) string {
	// Step 1: 构造属性名 CFString 并查询设备属性引用。
	k := cfString(api, keyName)
	if k == 0 {
		return ""
	}
	defer api.cfRelease(k)
	val := api.ioHIDDeviceGetProperty(dev, k)
	if val == 0 || api.cfGetTypeID(val) != api.cfStringGetTypeID() {
		return ""
	}

	// Step 2: 将 CFString 导出为 UTF-8 C 字符串并按 NUL 截断。
	buf := make([]byte, 256)
	if !api.cfStringGetCString(val, &buf[0], int64(len(buf)), kCFStringEncodingUTF8) {
		return ""
	}
	for i, c := range buf {
		if c == 0 {
			return string(buf[:i])
		}
	}
	return string(buf)
}

// ListMatchingHIDDevices 只读枚举匹配 filterVID（为 0 时返回全部）的 macOS IOHIDDevice 接口。
func ListMatchingHIDDevices(filterVID uint16) ([]HIDDeviceInfo, error) {
	// Step 1: 加载 IOKit 接口并获取 IOHIDDevice 服务迭代器。
	api, err := getDarwinHIDAPI()
	if err != nil {
		return nil, err
	}
	className := append([]byte("IOHIDDevice"), 0)
	matching := api.ioServiceMatching(&className[0])
	if matching == 0 {
		return nil, errors.New("IOServiceMatching(IOHIDDevice) returned nil")
	}
	var iter uint32
	ret := api.ioServiceGetMatchingServices(0, matching, &iter)
	if ret != kIOReturnSuccess {
		if iter != 0 {
			api.ioObjectRelease(iter)
		}
		return nil, fmt.Errorf("IOServiceGetMatchingServices failed: 0x%08x", uint32(ret))
	}
	if iter == 0 {
		return nil, nil
	}
	defer api.ioObjectRelease(iter)

	// Step 2: 逐个读取接口元数据并按 filterVID 过滤收集结果。
	var out []HIDDeviceInfo
	for {
		svc := api.ioIteratorNext(iter)
		if svc == 0 {
			break
		}
		if info, ok := readHIDServiceInfo(api, svc, filterVID); ok {
			out = append(out, info)
		}
	}
	return out, nil
}

// readHIDServiceInfo 从单个 IOService 句柄读取 HID 接口元数据并释放临时内核引用。
func readHIDServiceInfo(api *darwinHIDAPI, svc uint32, filterVID uint16) (HIDDeviceInfo, bool) {
	// Step 1: 创建临时 IOHIDDevice 并在退出时释放全部引用。
	dev := api.ioHIDDeviceCreate(0, svc)
	api.ioObjectRelease(svc)
	if dev == 0 {
		return HIDDeviceInfo{}, false
	}
	defer api.cfRelease(dev)

	// Step 2: 过滤厂商 ID 并提取完整的 HID 属性摘要。
	vid, _ := getDeviceInt32Prop(api, dev, "VendorID")
	if filterVID != 0 && uint16(vid) != filterVID {
		return HIDDeviceInfo{}, false
	}
	pid, _ := getDeviceInt32Prop(api, dev, "ProductID")
	up, _ := getDeviceInt32Prop(api, dev, "PrimaryUsagePage")
	u, _ := getDeviceInt32Prop(api, dev, "PrimaryUsage")
	maxIn, _ := getDeviceInt32Prop(api, dev, "MaxInputReportSize")
	maxOut, _ := getDeviceInt32Prop(api, dev, "MaxOutputReportSize")
	return HIDDeviceInfo{
		VendorID:         uint16(vid),
		ProductID:        uint16(pid),
		PrimaryUsagePage: uint16(up),
		PrimaryUsage:     uint16(u),
		Product:          getDeviceStringProp(api, dev, "Product"),
		Manufacturer:     getDeviceStringProp(api, dev, "Manufacturer"),
		MaxInputReport:   maxIn,
		MaxOutputReport:  maxOut,
	}, true
}

// trySeizeInterface2 尽力以独占模式打开 AU05 接口 2（0x0C），防止离线 WorkBuddy 快捷键误弹窗。
func (t *IOKitTransport) trySeizeInterface2() {
	// Step 1: 枚举 IOHIDDevice 服务以定位 AU05 的标准 HID 接口 2。
	api := t.api
	if api == nil {
		return
	}
	className := append([]byte("IOHIDDevice"), 0)
	matching := api.ioServiceMatching(&className[0])
	if matching == 0 {
		return
	}
	var iter uint32
	if api.ioServiceGetMatchingServices(0, matching, &iter) != kIOReturnSuccess || iter == 0 {
		if iter != 0 {
			api.ioObjectRelease(iter)
		}
		return
	}
	defer api.ioObjectRelease(iter)

	// Step 2: 遍历接口并尝试对第一个匹配的接口 2 执行独占打开。
	for {
		svc := api.ioIteratorNext(iter)
		if svc == 0 {
			break
		}
		if t.trySeizeInterface2Service(svc) {
			return
		}
	}
}

// trySeizeInterface2Service 核验单个 IOService 是否为 AU05 接口 2 并尝试独占打开。
func (t *IOKitTransport) trySeizeInterface2Service(svc uint32) bool {
	// Step 1: 核验 VID/PID/UsagePage==0x0C 并执行 kIOHIDOptionsTypeSeizeDevice 打开。
	api := t.api
	dev := api.ioHIDDeviceCreate(0, svc)
	api.ioObjectRelease(svc)
	if dev == 0 {
		return false
	}
	vid, okV := getDeviceInt32Prop(api, dev, "VendorID")
	pid, okP := getDeviceInt32Prop(api, dev, "ProductID")
	up, okU := getDeviceInt32Prop(api, dev, "PrimaryUsagePage")
	if !okV || !okP || !okU || uint16(vid) != VendorID || uint16(pid) != ProductID || uint16(up) != standardHIDUsagePage {
		api.cfRelease(dev)
		return false
	}
	if ret := api.ioHIDDeviceOpen(dev, kIOHIDOptionsTypeSeizeDevice); ret != kIOReturnSuccess {
		api.cfRelease(dev)
		return false
	}

	// Step 2: 校验接口 3 仍在线且传输层未关闭，否则立即释放接口 2 避免泄漏。
	if t.isClosed() {
		api.ioHIDDeviceClose(dev, kIOHIDOptionsTypeNone)
		api.cfRelease(dev)
		return true
	}
	t.ioMu.Lock()
	if t.device == 0 || t.seizedIface2 != 0 {
		t.ioMu.Unlock()
		api.ioHIDDeviceClose(dev, kIOHIDOptionsTypeNone)
		api.cfRelease(dev)
		return true
	}
	t.seizedIface2 = dev
	t.ioMu.Unlock()
	return true
}

// Interface2Seized 返回当前是否已成功独占抓取 AU05 接口 2（0x0C）。
func (t *IOKitTransport) Interface2Seized() bool {
	t.ioMu.RLock()
	seized := t.seizedIface2 != 0
	t.ioMu.RUnlock()
	return seized
}

// RetryInterface2Seize 在获得输入监控权限后重试抓取 AU05 接口 2，返回最新独占状态。
func (t *IOKitTransport) RetryInterface2Seize() bool {
	// Step 1: 若未连接、已关闭、禁用抓取或已处于独占状态则直接返回当前状态。
	if t.SkipInterface2Seize || t.isClosed() || !t.IsConnected() {
		return t.Interface2Seized()
	}
	if t.Interface2Seized() {
		return true
	}

	// Step 2: 重新尝试独占打开接口 2 并返回结果。
	t.trySeizeInterface2()
	return t.Interface2Seized()
}
