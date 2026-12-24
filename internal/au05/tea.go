package au05

import (
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	// VendorID is the Ulanzi AU05 Vibe Key 2.4GHz USB-C receiver VID.
	VendorID uint16 = 0xFFF1
	// ProductID is the Ulanzi AU05 Vibe Key 2.4GHz USB-C receiver PID.
	ProductID uint16 = 0x00DD
	// VendorUsagePage is Interface 3's vendor-specific HID Usage Page.
	VendorUsagePage uint16 = 0xFFFC
	// VendorReportID is the HID Report ID on Interface 3 (0x55).
	VendorReportID uint8 = 0x55

	// ReportSize is the full HID report size on the wire: [0x55] + 63 ciphertext bytes.
	ReportSize = 64
	// PlaintextSize is the 64-byte logical frame size (8 TEA blocks of 8 bytes).
	PlaintextSize = 64
	// DecryptedValidSize is the 56 bytes (7 complete 8-byte blocks) recoverable from 63 ciphertext bytes.
	DecryptedValidSize = 56

	// TEARounds is the standard 32-round TEA cipher iteration count.
	TEARounds = 32
	// TEADelta is the TEA key-schedule constant.
	TEADelta uint32 = 0x9E3779B9
	// TEADecryptInitSum is TEADelta * 32 (mod 2^32).
	TEADecryptInitSum uint32 = 0xC6EF3720
)

// TEAKeyBytes is the fixed 16-byte TEA key used by AU05 firmware and Ulanzi Studio (kwdm.dylib).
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

// TEAEncryptBlock encrypts one 64-bit block (v0, v1) using 32-round TEA (NOT XTEA).
func TEAEncryptBlock(v0, v1 uint32, k [4]uint32) (uint32, uint32) {
	var sum uint32
	for range TEARounds {
		sum += TEADelta
		v0 += ((v1 << 4) + k[0]) ^ (v1 + sum) ^ ((v1 >> 5) + k[1])
		v1 += ((v0 << 4) + k[2]) ^ (v0 + sum) ^ ((v0 >> 5) + k[3])
	}
	return v0, v1
}

// TEADecryptBlock decrypts one 64-bit block (v0, v1) using 32-round TEA (NOT XTEA).
func TEADecryptBlock(v0, v1 uint32, k [4]uint32) (uint32, uint32) {
	sum := TEADecryptInitSum
	for range TEARounds {
		v1 -= ((v0 << 4) + k[2]) ^ (v0 + sum) ^ ((v0 >> 5) + k[3])
		v0 -= ((v1 << 4) + k[0]) ^ (v1 + sum) ^ ((v1 >> 5) + k[1])
		sum -= TEADelta
	}
	return v0, v1
}

// TEAEncrypt encrypts up to 64 bytes of plaintext into a 64-byte ciphertext buffer
// using TEA/ECB over 8 little-endian 8-byte blocks. Shorter inputs are zero-padded.
func TEAEncrypt(plaintext []byte) [PlaintextSize]byte {
	var in [PlaintextSize]byte
	copy(in[:], plaintext)

	var out [PlaintextSize]byte
	for off := 0; off < PlaintextSize; off += 8 {
		v0 := binary.LittleEndian.Uint32(in[off : off+4])
		v1 := binary.LittleEndian.Uint32(in[off+4 : off+8])
		e0, e1 := TEAEncryptBlock(v0, v1, teaKeyWords)
		binary.LittleEndian.PutUint32(out[off:off+4], e0)
		binary.LittleEndian.PutUint32(out[off+4:off+8], e1)
	}
	return out
}

// TEADecrypt decrypts the first 7 complete 8-byte blocks (56 bytes) of ciphertext.
// Because AU05 HID reports transmit only 63 ciphertext bytes (truncating byte 63),
// block 7 is incomplete and left as zeros in the returned 64-byte plaintext frame.
func TEADecrypt(ciphertext []byte) [PlaintextSize]byte {
	var out [PlaintextSize]byte
	limit := len(ciphertext)
	if limit > DecryptedValidSize {
		limit = DecryptedValidSize
	}
	limit &^= 7 // round down to full 8-byte blocks
	for off := 0; off < limit; off += 8 {
		v0 := binary.LittleEndian.Uint32(ciphertext[off : off+4])
		v1 := binary.LittleEndian.Uint32(ciphertext[off+4 : off+8])
		d0, d1 := TEADecryptBlock(v0, v1, teaKeyWords)
		binary.LittleEndian.PutUint32(out[off:off+4], d0)
		binary.LittleEndian.PutUint32(out[off+4:off+8], d1)
	}
	return out
}

// EncodeReport encrypts plaintext (zero-padded to 64 bytes) and frames it as a
// 64-byte HID output report: [0x55] + ciphertext[0:63].
func EncodeReport(plaintext []byte) [ReportSize]byte {
	ct := TEAEncrypt(plaintext)
	var report [ReportSize]byte
	report[0] = VendorReportID
	copy(report[1:], ct[:ReportSize-1])
	return report
}

// DecodeReport unframes and decrypts an inbound vendor HID report.
// It accepts either a 64-byte buffer prefixed with Report ID 0x55, or a 63-byte
// raw ciphertext payload (for callers where the HID layer stripped the Report ID).
func DecodeReport(report []byte) ([PlaintextSize]byte, error) {
	var zero [PlaintextSize]byte
	if len(report) == 0 {
		return zero, errors.New("au05: empty HID report")
	}

	var ct []byte
	switch {
	case len(report) >= ReportSize && report[0] == VendorReportID:
		ct = report[1:ReportSize]
	case len(report) == ReportSize-1:
		ct = report
	case len(report) >= DecryptedValidSize+1 && report[0] == VendorReportID:
		ct = report[1:]
	default:
		return zero, fmt.Errorf("au05: invalid HID report (len=%d, byte0=0x%02x)", len(report), report[0])
	}

	if len(ct) < DecryptedValidSize {
		return zero, fmt.Errorf("au05: ciphertext too short (%d < %d)", len(ct), DecryptedValidSize)
	}
	return TEADecrypt(ct), nil
}
