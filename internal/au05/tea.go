package au05

import (
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	// VendorID 为 Ulanzi AU05 Vibe Key 2.4GHz 接收器 USB 厂商 ID。
	VendorID uint16 = 0xFFF1
	// ProductID 为 Ulanzi AU05 Vibe Key 2.4GHz 接收器 USB 产品 ID。
	ProductID uint16 = 0x00DD
	// VendorUsagePage 为接口 3 的厂商自定义 HID Usage Page。
	VendorUsagePage uint16 = 0xFFFC
	// VendorReportID 为接口 3 厂商通道的 HID Report ID（0x55）。
	VendorReportID uint8 = 0x55

	// ReportSize 为线路上完整的 64 字节 HID 报文长度（1 字节 Report ID + 63 字节密文）。
	ReportSize = 64
	// PlaintextSize 为 64 字节逻辑明文帧长度（8 个 8 字节 TEA 分组）。
	PlaintextSize = 64
	// DecryptedValidSize 为 63 字节密文中可完整还原的前 7 个分组（56 字节）。
	DecryptedValidSize = 56

	// TEARounds 为标准 32 轮 TEA 加密迭代轮数。
	TEARounds = 32
	// TEADelta 为 TEA 密钥调度常量。
	TEADelta uint32 = 0x9E3779B9
	// TEADecryptInitSum 为解密初始累加和（TEADelta * 32 mod 2^32）。
	TEADecryptInitSum uint32 = 0xC6EF3720
)

// TEAKeyBytes 为 AU05 固件与 Ulanzi Studio（kwdm.dylib）共用的固定 16 字节 TEA 密钥。
var TEAKeyBytes = [16]byte{
	0xca, 0xba, 0xa5, 0xca,
	0x6d, 0x8a, 0x2a, 0xbc,
	0xba, 0x9e, 0x5a, 0xca,
	0xca, 0x8b, 0xb8, 0x9b,
}

var teaKeyWords = [4]uint32{
	binary.LittleEndian.Uint32(TEAKeyBytes[0:4]),
	binary.LittleEndian.Uint32(TEAKeyBytes[4:8]),
	binary.LittleEndian.Uint32(TEAKeyBytes[8:12]),
	binary.LittleEndian.Uint32(TEAKeyBytes[12:16]),
}

// TEAEncryptBlock 使用标准 32 轮 TEA 算法（非 XTEA）加密单个 64 位分组。
func TEAEncryptBlock(v0, v1 uint32, k [4]uint32) (uint32, uint32) {
	// Step 1: 展开 4 字密钥并初始化轮常量累加器。
	k0, k1, k2, k3 := k[0], k[1], k[2], k[3]
	var sum uint32
	// Step 2: 执行 32 轮标准 TEA Feistel 加密迭代。
	for range TEARounds {
		sum += TEADelta
		v0 += ((v1 << 4) + k0) ^ (v1 + sum) ^ ((v1 >> 5) + k1)
		v1 += ((v0 << 4) + k2) ^ (v0 + sum) ^ ((v0 >> 5) + k3)
	}
	return v0, v1
}

// TEADecryptBlock 使用标准 32 轮 TEA 算法（非 XTEA）解密单个 64 位分组。
func TEADecryptBlock(v0, v1 uint32, k [4]uint32) (uint32, uint32) {
	// Step 1: 展开 4 字密钥并加载第 32 轮初始累加和。
	k0, k1, k2, k3 := k[0], k[1], k[2], k[3]
	sum := TEADecryptInitSum
	// Step 2: 逆序执行 32 轮标准 TEA Feistel 解密迭代。
	for range TEARounds {
		v1 -= ((v0 << 4) + k2) ^ (v0 + sum) ^ ((v0 >> 5) + k3)
		v0 -= ((v1 << 4) + k0) ^ (v1 + sum) ^ ((v1 >> 5) + k1)
		sum -= TEADelta
	}
	return v0, v1
}

// TEAEncryptInto 将最多 64 字节明文零分配加密写入 dst，不足部分以 0 补齐。
func TEAEncryptInto(dst *[PlaintextSize]byte, plaintext []byte) {
	// Step 1: 将输入明文复制到固定 64 字节栈缓冲区（不足部分自动补零）。
	var in [PlaintextSize]byte
	copy(in[:], plaintext)

	// Step 2: 提升密钥字到寄存器并按 8 字节小端分组执行 32 轮 TEA/ECB 加密。
	k0, k1, k2, k3 := teaKeyWords[0], teaKeyWords[1], teaKeyWords[2], teaKeyWords[3]
	for off := 0; off < PlaintextSize; off += 8 {
		v0 := binary.LittleEndian.Uint32(in[off : off+4])
		v1 := binary.LittleEndian.Uint32(in[off+4 : off+8])
		var sum uint32
		for range TEARounds {
			sum += TEADelta
			v0 += ((v1 << 4) + k0) ^ (v1 + sum) ^ ((v1 >> 5) + k1)
			v1 += ((v0 << 4) + k2) ^ (v0 + sum) ^ ((v0 >> 5) + k3)
		}
		binary.LittleEndian.PutUint32(dst[off:off+4], v0)
		binary.LittleEndian.PutUint32(dst[off+4:off+8], v1)
	}
}

// TEAEncrypt 将明文按 8 字节小端分组加密为 64 字节 TEA/ECB 密文。
func TEAEncrypt(plaintext []byte) [PlaintextSize]byte {
	var out [PlaintextSize]byte
	TEAEncryptInto(&out, plaintext)
	return out
}

// TEADecryptInto 零分配解密密文前 7 个完整分组（56 字节）到 dst，并将尾部 8 字节清零。
func TEADecryptInto(dst *[PlaintextSize]byte, ciphertext []byte) {
	// Step 1: 计算可解密的完整 8 字节分组上限（最多 56 字节）。
	limit := len(ciphertext)
	if limit > DecryptedValidSize {
		limit = DecryptedValidSize
	}
	limit &^= 7

	// Step 2: 逐分组执行 32 轮 TEA 解密并写回小端明文字节。
	k0, k1, k2, k3 := teaKeyWords[0], teaKeyWords[1], teaKeyWords[2], teaKeyWords[3]
	for off := 0; off < limit; off += 8 {
		v0 := binary.LittleEndian.Uint32(ciphertext[off : off+4])
		v1 := binary.LittleEndian.Uint32(ciphertext[off+4 : off+8])
		sum := TEADecryptInitSum
		for range TEARounds {
			v1 -= ((v0 << 4) + k2) ^ (v0 + sum) ^ ((v0 >> 5) + k3)
			v0 -= ((v1 << 4) + k0) ^ (v1 + sum) ^ ((v1 >> 5) + k1)
			sum -= TEADelta
		}
		binary.LittleEndian.PutUint32(dst[off:off+4], v0)
		binary.LittleEndian.PutUint32(dst[off+4:off+8], v1)
	}

	// Step 3: 将不可还原的尾部填充区清零。
	for i := limit; i < PlaintextSize; i++ {
		dst[i] = 0
	}
}

// TEADecrypt 解密 AU05 密文前 7 个完整分组（56 字节），尾部 8 字节保持为零。
func TEADecrypt(ciphertext []byte) [PlaintextSize]byte {
	var out [PlaintextSize]byte
	TEADecryptInto(&out, ciphertext)
	return out
}

// EncodeReportInto 将 64 字节明文零分配加密并封装为 64 字节 HID 输出报文（[0x55] + ct[0:63]）。
func EncodeReportInto(dst *[ReportSize]byte, pt *[PlaintextSize]byte) {
	// Step 1: 写入厂商 Report ID 并加密前 7 个完整分组到 dst[1:57]。
	dst[0] = VendorReportID
	k0, k1, k2, k3 := teaKeyWords[0], teaKeyWords[1], teaKeyWords[2], teaKeyWords[3]
	for off := 0; off < DecryptedValidSize; off += 8 {
		v0 := binary.LittleEndian.Uint32(pt[off : off+4])
		v1 := binary.LittleEndian.Uint32(pt[off+4 : off+8])
		var sum uint32
		for range TEARounds {
			sum += TEADelta
			v0 += ((v1 << 4) + k0) ^ (v1 + sum) ^ ((v1 >> 5) + k1)
			v1 += ((v0 << 4) + k2) ^ (v0 + sum) ^ ((v0 >> 5) + k3)
		}
		binary.LittleEndian.PutUint32(dst[1+off:5+off], v0)
		binary.LittleEndian.PutUint32(dst[5+off:9+off], v1)
	}

	// Step 2: 加密第 8 分组并按协议截断写入前 7 字节到 dst[57:64]。
	v0 := binary.LittleEndian.Uint32(pt[56:60])
	v1 := binary.LittleEndian.Uint32(pt[60:64])
	var sum uint32
	for range TEARounds {
		sum += TEADelta
		v0 += ((v1 << 4) + k0) ^ (v1 + sum) ^ ((v1 >> 5) + k1)
		v1 += ((v0 << 4) + k2) ^ (v0 + sum) ^ ((v0 >> 5) + k3)
	}
	binary.LittleEndian.PutUint32(dst[57:61], v0)
	dst[61] = byte(v1)
	dst[62] = byte(v1 >> 8)
	dst[63] = byte(v1 >> 16)
}

// EncodeReport 将明文切片封装为 64 字节带 Report ID 0x55 的加密 HID 报文。
func EncodeReport(plaintext []byte) [ReportSize]byte {
	var pt [PlaintextSize]byte
	copy(pt[:], plaintext)
	var report [ReportSize]byte
	EncodeReportInto(&report, &pt)
	return report
}

var (
	errEmptyReport   = errors.New("au05: empty HID report")
	errInvalidReport = errors.New("au05: invalid HID report")
)

// DecodeReportInto 零分配解包并解密入站厂商 HID 报文（兼容 64 字节带 0x55 头与 63 字节裸密文）。
func DecodeReportInto(dst *[PlaintextSize]byte, wire []byte) error {
	// Step 1: 校验报文非空并按长度与 Report ID 剥离密文载荷。
	if len(wire) == 0 {
		return errEmptyReport
	}
	var ct []byte
	switch {
	case len(wire) >= ReportSize && wire[0] == VendorReportID:
		ct = wire[1:ReportSize]
	case len(wire) == ReportSize-1:
		ct = wire
	case len(wire) >= DecryptedValidSize+1 && wire[0] == VendorReportID:
		ct = wire[1:]
	default:
		return fmt.Errorf("%w (len=%d, byte0=0x%02x)", errInvalidReport, len(wire), wire[0])
	}

	// Step 2: 校验有效密文长度并执行 TEA 解密。
	if len(ct) < DecryptedValidSize {
		return fmt.Errorf("au05: ciphertext too short (%d < %d)", len(ct), DecryptedValidSize)
	}
	TEADecryptInto(dst, ct)
	return nil
}

// DecodeReport 解包并解密入站 AU05 厂商 HID 报文。
func DecodeReport(report []byte) ([PlaintextSize]byte, error) {
	var out [PlaintextSize]byte
	if err := DecodeReportInto(&out, report); err != nil {
		return [PlaintextSize]byte{}, err
	}
	return out, nil
}
