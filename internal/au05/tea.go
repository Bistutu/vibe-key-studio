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
	k0, k1, k2, k3 := k[0], k[1], k[2], k[3]
	var sum uint32
	for range TEARounds {
		sum += TEADelta
		v0 += ((v1 << 4) + k0) ^ (v1 + sum) ^ ((v1 >> 5) + k1)
		v1 += ((v0 << 4) + k2) ^ (v0 + sum) ^ ((v0 >> 5) + k3)
	}
	return v0, v1
}

// TEADecryptBlock decrypts one 64-bit block (v0, v1) using 32-round TEA (NOT XTEA).
func TEADecryptBlock(v0, v1 uint32, k [4]uint32) (uint32, uint32) {
	k0, k1, k2, k3 := k[0], k[1], k[2], k[3]
	sum := TEADecryptInitSum
	for range TEARounds {
		v1 -= ((v0 << 4) + k2) ^ (v0 + sum) ^ ((v0 >> 5) + k3)
		v0 -= ((v1 << 4) + k0) ^ (v1 + sum) ^ ((v1 >> 5) + k1)
		sum -= TEADelta
	}
	return v0, v1
}

// TEAEncryptInto encrypts up to 64 bytes of plaintext into dst with zero heap allocations.
// Shorter inputs are zero-padded.
func TEAEncryptInto(dst *[PlaintextSize]byte, plaintext []byte) {
	var in [PlaintextSize]byte
	copy(in[:], plaintext)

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

// TEAEncrypt encrypts up to 64 bytes of plaintext into a 64-byte ciphertext buffer
// using TEA/ECB over 8 little-endian 8-byte blocks. Shorter inputs are zero-padded.
func TEAEncrypt(plaintext []byte) [PlaintextSize]byte {
	var out [PlaintextSize]byte
	TEAEncryptInto(&out, plaintext)
	return out
}

// TEADecryptInto decrypts the first 7 complete 8-byte blocks (56 bytes) of ciphertext
// directly into dst with zero heap allocations, zeroing the trailing 8 bytes.
func TEADecryptInto(dst *[PlaintextSize]byte, ciphertext []byte) {
	limit := len(ciphertext)
	if limit > DecryptedValidSize {
		limit = DecryptedValidSize
	}
	limit &^= 7 // round down to full 8-byte blocks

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
	for i := limit; i < PlaintextSize; i++ {
		dst[i] = 0
	}
}

// TEADecrypt decrypts the first 7 complete 8-byte blocks (56 bytes) of ciphertext.
// Because AU05 HID reports transmit only 63 ciphertext bytes (truncating byte 63),
// block 7 is incomplete and left as zeros in the returned 64-byte plaintext frame.
func TEADecrypt(ciphertext []byte) [PlaintextSize]byte {
	var out [PlaintextSize]byte
	TEADecryptInto(&out, ciphertext)
	return out
}

// EncodeReportInto encrypts a 64-byte plaintext frame directly into a 64-byte HID output
// report ([0x55] + ciphertext[0:63]) with zero heap allocations and no intermediate copy.
func EncodeReportInto(dst *[ReportSize]byte, pt *[PlaintextSize]byte) {
	dst[0] = VendorReportID
	k0, k1, k2, k3 := teaKeyWords[0], teaKeyWords[1], teaKeyWords[2], teaKeyWords[3]

	// Encrypt first 7 complete blocks directly into dst[1:57].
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

	// Block 7 (bytes 56..63): write 7 of 8 ciphertext bytes into dst[57:64] (byte 63 truncated).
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

// EncodeReport encrypts plaintext (zero-padded to 64 bytes) and frames it as a
// 64-byte HID output report: [0x55] + ciphertext[0:63].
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

// DecodeReportInto unframes and decrypts an inbound vendor HID report directly into dst
// with zero heap allocations on the success path.
// It accepts either a 64-byte buffer prefixed with Report ID 0x55, or a 63-byte
// raw ciphertext payload (for callers where the HID layer stripped the Report ID).
func DecodeReportInto(dst *[PlaintextSize]byte, wire []byte) error {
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

	if len(ct) < DecryptedValidSize {
		return fmt.Errorf("au05: ciphertext too short (%d < %d)", len(ct), DecryptedValidSize)
	}
	TEADecryptInto(dst, ct)
	return nil
}

// DecodeReport unframes and decrypts an inbound vendor HID report.
func DecodeReport(report []byte) ([PlaintextSize]byte, error) {
	var out [PlaintextSize]byte
	if err := DecodeReportInto(&out, report); err != nil {
		return [PlaintextSize]byte{}, err
	}
	return out, nil
}
