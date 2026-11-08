// Package format defines the on-Drive encrypted chunk format (v1).
//
// A file is split into logical chunks of up to ChunkSize plaintext bytes; each
// chunk becomes one Drive object:
//
//	header (16 B) = magic "PNK1" | version (1) | reserved (3) | salt (8)
//	segments      = AES-256-GCM(SegmentSize plaintext) || 16 B tag, repeated
//
// Segment nonce = salt || segment index (u32 BE). The salt is random per chunk
// upload, so retries never reuse a nonce under the file's DEK even if the bytes
// differ. Each segment's AAD binds version, file ID, chunk index, segment index
// and a final-segment flag, so segments cannot be reordered, moved between
// chunks or files, or truncated at a segment boundary without detection.
// Changing anything here requires a new version and a DECISIONS.md entry.
package format

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	Version     = 1
	ChunkSize   = 64 << 20 // logical plaintext bytes per Drive object
	SegmentSize = 1 << 20  // plaintext bytes per AEAD segment
	HeaderSize  = 16
	TagSize     = 16
	KeySize     = 32
)

var (
	magic        = [4]byte{'P', 'N', 'K', '1'}
	ErrCorrupt   = errors.New("format: chunk is corrupt or was tampered with")
	ErrBadHeader = errors.New("format: unknown chunk header")
)

// EncryptedSize is the Drive object size for a chunk of n plaintext bytes.
func EncryptedSize(n int64) int64 {
	segs := (n + SegmentSize - 1) / SegmentSize
	if segs == 0 {
		segs = 1 // an empty chunk still carries one authenticated empty segment
	}
	return HeaderSize + n + segs*TagSize
}

// NewKey returns a random 256-bit key (used for per-file DEKs).
func NewKey() []byte {
	k := make([]byte, KeySize)
	if _, err := rand.Read(k); err != nil {
		panic(err)
	}
	return k
}

func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != KeySize { // aes.NewCipher would silently accept AES-128/192
		return nil, fmt.Errorf("format: key must be %d bytes", KeySize)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func aad(fileID [12]byte, chunk, seg uint32, final bool) []byte {
	b := make([]byte, 0, 1+12+4+4+1)
	b = append(b, Version)
	b = append(b, fileID[:]...)
	b = binary.BigEndian.AppendUint32(b, chunk)
	b = binary.BigEndian.AppendUint32(b, seg)
	if final {
		return append(b, 1)
	}
	return append(b, 0)
}

func nonce(salt [8]byte, seg uint32) []byte {
	return binary.BigEndian.AppendUint32(salt[:], seg)
}

// EncryptChunk reads exactly n plaintext bytes from src and writes the
// encrypted chunk object to dst, holding at most one segment in memory.
func EncryptChunk(dst io.Writer, src io.Reader, n int64, dek []byte, fileID [12]byte, chunk uint32) error {
	if n < 0 || n > ChunkSize {
		return fmt.Errorf("format: chunk size %d out of range", n)
	}
	gcm, err := newGCM(dek)
	if err != nil {
		return err
	}
	var salt [8]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return err
	}
	hdr := make([]byte, HeaderSize)
	copy(hdr, magic[:])
	hdr[4] = Version
	copy(hdr[8:], salt[:])
	if _, err := dst.Write(hdr); err != nil {
		return err
	}

	buf := make([]byte, SegmentSize, SegmentSize+TagSize)
	for seg := uint32(0); ; seg++ {
		size := min(n-int64(seg)*SegmentSize, SegmentSize)
		if _, err := io.ReadFull(src, buf[:size]); err != nil {
			return fmt.Errorf("format: reading plaintext: %w", err)
		}
		final := int64(seg+1)*SegmentSize >= n
		ct := gcm.Seal(buf[:0], nonce(salt, seg), buf[:size], aad(fileID, chunk, seg, final))
		if _, err := dst.Write(ct); err != nil {
			return err
		}
		if final {
			return nil
		}
	}
}

// DecryptChunk reads one encrypted chunk object from src and writes plaintext
// to dst. Plaintext of a segment is only written after it authenticates; on
// error, earlier verified segments may already have been written.
func DecryptChunk(dst io.Writer, src io.Reader, dek []byte, fileID [12]byte, chunk uint32) error {
	gcm, err := newGCM(dek)
	if err != nil {
		return err
	}
	hdr := make([]byte, HeaderSize)
	if _, err := io.ReadFull(src, hdr); err != nil {
		return ErrCorrupt
	}
	if [4]byte(hdr[:4]) != magic || hdr[4] != Version {
		return ErrBadHeader
	}
	salt := [8]byte(hdr[8:16])

	// Read one byte ahead so we know whether the current segment is the last.
	buf := make([]byte, SegmentSize+TagSize+1)
	have := 0
	for seg := uint32(0); ; seg++ {
		n, err := io.ReadFull(src, buf[have:])
		have += n
		final := err == io.ErrUnexpectedEOF || err == io.EOF
		if err != nil && !final {
			return err
		}
		segLen := min(have, SegmentSize+TagSize)
		if segLen < TagSize {
			return ErrCorrupt
		}
		pt, err := gcm.Open(nil, nonce(salt, seg), buf[:segLen], aad(fileID, chunk, seg, final))
		if err != nil {
			return ErrCorrupt
		}
		if _, err := dst.Write(pt); err != nil {
			return err
		}
		if final {
			return nil
		}
		have = copy(buf, buf[segLen:have])
	}
}

// ParseHeader validates a chunk header and returns its nonce salt.
func ParseHeader(hdr []byte) ([8]byte, error) {
	if len(hdr) < HeaderSize || [4]byte(hdr[:4]) != magic || hdr[4] != Version {
		return [8]byte{}, ErrBadHeader
	}
	return [8]byte(hdr[8:16]), nil
}

// Span maps the plaintext range [off, off+n) of a chunk holding size bytes to
// the segments that cover it and their location in the encrypted object.
func Span(size, off, n int64) (first, last uint32, encOff, encLen int64) {
	first = uint32(off / SegmentSize)
	last = uint32((off + n - 1) / SegmentSize)
	encOff = HeaderSize + int64(first)*(SegmentSize+TagSize)
	end := min(int64(last+1)*SegmentSize, size) // plaintext end of the last segment
	encLen = end - int64(first)*SegmentSize + int64(last-first+1)*TagSize
	return
}

// DecryptSegments reads segments first..last of a chunk (src positioned at
// segment first), authenticates each one, and writes plaintext bytes
// [skip, skip+n) of that run to dst. size is the chunk's plaintext length,
// needed to recognise its final segment.
func DecryptSegments(dst io.Writer, src io.Reader, dek []byte, fileID [12]byte, chunk uint32, salt [8]byte,
	size int64, first, last uint32, skip, n int64) error {
	gcm, err := newGCM(dek)
	if err != nil {
		return err
	}
	finalSeg := uint32(0)
	if size > 0 {
		finalSeg = uint32((size - 1) / SegmentSize)
	}
	buf := make([]byte, SegmentSize+TagSize)
	for seg := first; seg <= last; seg++ {
		plain := min(size-int64(seg)*SegmentSize, SegmentSize)
		ct := buf[:plain+TagSize]
		if _, err := io.ReadFull(src, ct); err != nil {
			return ErrCorrupt
		}
		pt, err := gcm.Open(ct[:0], nonce(salt, seg), ct, aad(fileID, chunk, seg, seg == finalSeg))
		if err != nil {
			return ErrCorrupt
		}
		if skip >= int64(len(pt)) {
			skip -= int64(len(pt))
			continue
		}
		pt = pt[skip:]
		skip = 0
		if int64(len(pt)) > n {
			pt = pt[:n]
		}
		if _, err := dst.Write(pt); err != nil {
			return err
		}
		n -= int64(len(pt))
		if n == 0 {
			return nil
		}
	}
	return nil
}
