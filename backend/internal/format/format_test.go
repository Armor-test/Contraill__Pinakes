package format

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"testing"
)

var fileID = [12]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}

func random(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

func encrypt(t *testing.T, pt, dek []byte, chunk uint32) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := EncryptChunk(&out, bytes.NewReader(pt), int64(len(pt)), dek, fileID, chunk); err != nil {
		t.Fatal(err)
	}
	if int64(out.Len()) != EncryptedSize(int64(len(pt))) {
		t.Fatalf("size %d, EncryptedSize says %d", out.Len(), EncryptedSize(int64(len(pt))))
	}
	return out.Bytes()
}

func decrypt(ct, dek []byte, id [12]byte, chunk uint32) ([]byte, error) {
	var out bytes.Buffer
	err := DecryptChunk(&out, bytes.NewReader(ct), dek, id, chunk)
	return out.Bytes(), err
}

func TestRoundTrip(t *testing.T) {
	dek := NewKey()
	for _, n := range []int{0, 1, SegmentSize - 1, SegmentSize, SegmentSize + 1, 3*SegmentSize + 5, ChunkSize} {
		pt := random(n)
		got, err := decrypt(encrypt(t, pt, dek, 7), dek, fileID, 7)
		if err != nil {
			t.Fatalf("n=%d: %v", n, err)
		}
		if sha256.Sum256(got) != sha256.Sum256(pt) {
			t.Fatalf("n=%d: plaintext mismatch", n)
		}
	}
}

func TestEncryptionIsRandomized(t *testing.T) {
	dek, pt := NewKey(), random(100)
	if bytes.Equal(encrypt(t, pt, dek, 0), encrypt(t, pt, dek, 0)) {
		t.Fatal("same plaintext produced identical ciphertext; salt not random")
	}
}

func TestTamperingIsDetected(t *testing.T) {
	dek := NewKey()
	pt := random(3*SegmentSize + 5) // 4 segments
	ct := encrypt(t, pt, dek, 3)
	seg := SegmentSize + TagSize

	mutate := map[string]func([]byte) []byte{
		"flip salt":          func(b []byte) []byte { b[10] ^= 1; return b },
		"flip first segment": func(b []byte) []byte { b[HeaderSize+5] ^= 1; return b },
		"flip last tag":      func(b []byte) []byte { b[len(b)-1] ^= 1; return b },
		"drop last segment":  func(b []byte) []byte { return b[:HeaderSize+3*seg] },
		"drop partial tail":  func(b []byte) []byte { return b[:len(b)-3] },
		"append garbage":     func(b []byte) []byte { return append(b, 0) },
		"header only":        func(b []byte) []byte { return b[:HeaderSize] },
		"swap segments 0/1": func(b []byte) []byte {
			s0 := bytes.Clone(b[HeaderSize : HeaderSize+seg])
			copy(b[HeaderSize:], b[HeaderSize+seg:HeaderSize+2*seg])
			copy(b[HeaderSize+seg:], s0)
			return b
		},
	}
	for name, m := range mutate {
		if _, err := decrypt(m(bytes.Clone(ct)), dek, fileID, 3); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: want ErrCorrupt, got %v", name, err)
		}
	}

	if _, err := decrypt(ct, dek, fileID, 4); !errors.Is(err, ErrCorrupt) {
		t.Error("chunk moved to another index was accepted")
	}
	other := fileID
	other[0] ^= 1
	if _, err := decrypt(ct, dek, other, 3); !errors.Is(err, ErrCorrupt) {
		t.Error("chunk moved to another file was accepted")
	}
	if _, err := decrypt(ct, NewKey(), fileID, 3); !errors.Is(err, ErrCorrupt) {
		t.Error("wrong key accepted")
	}
	bad := bytes.Clone(ct)
	bad[4] = 99
	if _, err := decrypt(bad, dek, fileID, 3); !errors.Is(err, ErrBadHeader) {
		t.Errorf("unknown version: want ErrBadHeader, got %v", err)
	}
}

func TestEncryptRejectsBadInput(t *testing.T) {
	dek := NewKey()
	var out bytes.Buffer
	if err := EncryptChunk(&out, bytes.NewReader(random(10)), 11, dek, fileID, 0); err == nil {
		t.Error("short source accepted")
	}
	if err := EncryptChunk(&out, bytes.NewReader(nil), ChunkSize+1, dek, fileID, 0); err == nil {
		t.Error("oversized chunk accepted")
	}
	if err := EncryptChunk(&out, bytes.NewReader(nil), 0, dek[:16], fileID, 0); err == nil {
		t.Error("AES-128 key accepted")
	}
}

func TestRangeDecryption(t *testing.T) {
	dek := NewKey()
	pt := random(3*SegmentSize + 777)
	ct := encrypt(t, pt, dek, 9)
	salt, err := ParseHeader(ct[:HeaderSize])
	if err != nil {
		t.Fatal(err)
	}
	size := int64(len(pt))
	for _, r := range [][2]int64{
		{0, 1}, {5, 100}, // inside the first segment
		{SegmentSize - 10, 20},                // across a segment boundary
		{SegmentSize, SegmentSize},            // exactly one segment
		{100, 2*SegmentSize + 50},             // spanning three segments
		{size - 1, 1}, {3 * SegmentSize, 777}, // the short final segment
		{0, size}, // everything
	} {
		off, n := r[0], r[1]
		first, last, encOff, encLen := Span(size, off, n)
		var out bytes.Buffer
		src := bytes.NewReader(ct[encOff : encOff+encLen])
		skip := off - int64(first)*SegmentSize
		if err := DecryptSegments(&out, src, dek, fileID, 9, salt, size, first, last, skip, n); err != nil {
			t.Fatalf("range %v: %v", r, err)
		}
		if !bytes.Equal(out.Bytes(), pt[off:off+n]) {
			t.Fatalf("range %v: bytes differ", r)
		}
	}

	// A tampered segment inside the range is still detected.
	bad := bytes.Clone(ct)
	bad[HeaderSize+SegmentSize+TagSize+3] ^= 1
	first, last, encOff, encLen := Span(size, SegmentSize, 10)
	if err := DecryptSegments(&bytes.Buffer{}, bytes.NewReader(bad[encOff:encOff+encLen]), dek, fileID, 9, salt, size, first, last, 0, 10); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("want ErrCorrupt, got %v", err)
	}
}
