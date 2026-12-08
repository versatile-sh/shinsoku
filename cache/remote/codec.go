// Package remote speaks the Turborepo remote cache HTTP API: a client, a self-hosted server, the artifact archive and a tier
// that puts the client behind the local cache.
package remote

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// ErrUnsupported is returned for an archive in a form this package does not read; the caller treats it as a miss.
var ErrUnsupported = errors.New("unsupported archive")

// MaxArtifact bounds an archive, before and after decoding.
const MaxArtifact = 1 << 30

const (
	zstdMagic  = 0xFD2FB528
	zstdFrame  = 32 << 20
	zstdBlock  = 128 << 10
	zstdSingle = 0xE0
)

func encodeZstd(data []byte) []byte {
	var out bytes.Buffer
	for first := true; first || len(data) > 0; first = false {
		n := min(len(data), zstdFrame)
		frame := data[:n]
		data = data[n:]
		_ = binary.Write(&out, binary.LittleEndian, uint32(zstdMagic))
		out.WriteByte(zstdSingle)
		_ = binary.Write(&out, binary.LittleEndian, uint64(n))
		for last := false; !last; {
			m := min(len(frame), zstdBlock)
			last = m == len(frame)
			head := uint32(m)<<3 | 0<<1
			if last {
				head |= 1
			}
			out.Write([]byte{byte(head & 0xff), byte(head >> 8 & 0xff), byte(head >> 16 & 0xff)})
			out.Write(frame[:m])
			frame = frame[m:]
		}
	}
	return out.Bytes()
}

func unsupported(what string) error { return fmt.Errorf("%s: %w", what, ErrUnsupported) }

type zstdReader struct {
	r     *bufio.Reader
	store []byte
	buf   []byte
	open  bool
	sum   bool
	err   error
}

func (z *zstdReader) Read(p []byte) (int, error) {
	for len(z.buf) == 0 {
		if z.err != nil {
			return 0, z.err
		}
		z.err = z.next()
	}
	n := copy(p, z.buf)
	z.buf = z.buf[n:]
	return n, nil
}

func (z *zstdReader) frame() error {
	var head [5]byte
	if _, err := io.ReadFull(z.r, head[:]); err != nil || binary.LittleEndian.Uint32(head[:]) != zstdMagic {
		return unsupported("zstd frame")
	}
	fhd := head[4]
	if fhd&0x08 != 0 || fhd&0x03 != 0 {
		return unsupported("zstd dictionary or reserved bit")
	}
	single := fhd&0x20 != 0
	skip := 0
	if !single {
		skip = 1
	}
	switch fhd >> 6 {
	case 0:
		if single {
			skip++
		}
	case 1:
		skip += 2
	case 2:
		skip += 4
	case 3:
		skip += 8
	}
	if _, err := z.r.Discard(skip); err != nil {
		return unsupported("zstd header")
	}
	z.open, z.sum = true, fhd&0x04 != 0
	return nil
}

func (z *zstdReader) next() error {
	if !z.open {
		if _, err := z.r.Peek(1); errors.Is(err, io.EOF) {
			return io.EOF
		}
		if err := z.frame(); err != nil {
			return err
		}
	}
	var h [3]byte
	if _, err := io.ReadFull(z.r, h[:]); err != nil {
		return unsupported("zstd block header")
	}
	head := uint32(h[0]) | uint32(h[1])<<8 | uint32(h[2])<<16
	size := int(head >> 3)
	if size > zstdBlock {
		return unsupported("zstd block over 128 KiB")
	}
	if z.store == nil {
		z.store = make([]byte, zstdBlock)
	}
	switch (head >> 1) & 3 {
	case 0:
		if _, err := io.ReadFull(z.r, z.store[:size]); err != nil {
			return unsupported("zstd raw block")
		}
	case 1:
		b, err := z.r.ReadByte()
		if err != nil {
			return unsupported("zstd rle block")
		}
		for i := range size {
			z.store[i] = b
		}
	default:
		return unsupported("zstd compressed block (this build reads only stored blocks)")
	}
	z.buf = z.store[:size]
	if head&1 == 1 {
		z.open = false
		if !z.sum {
			return nil
		}
		if _, err := z.r.Discard(4); err != nil {
			return unsupported("zstd checksum")
		}
	}
	return nil
}

type capped struct {
	r    io.Reader
	left int64
}

func (c *capped) Read(p []byte) (int, error) {
	if c.left <= 0 {
		var probe [1]byte
		n, err := c.r.Read(probe[:])
		if n > 0 || err == nil {
			return 0, unsupported("archive over the size limit")
		}
		return 0, err
	}
	if int64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	return n, err
}

// Member is one file of an archive: its name, mode and content.
type Member struct {
	Name string
	Mode int64
	Data []byte
}

// Pack writes members as a tar inside a zstd frame of stored blocks, the form a Turborepo client reads.
func Pack(members []Member) ([]byte, error) {
	var raw bytes.Buffer
	tw := tar.NewWriter(&raw)
	for _, m := range members {
		if err := tw.WriteHeader(&tar.Header{Name: m.Name, Mode: m.Mode, Size: int64(len(m.Data)), Typeflag: tar.TypeReg, Format: tar.FormatPAX}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(m.Data); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return encodeZstd(raw.Bytes()), nil
}

// Each calls fn with every regular file of a zstd or gzip tar read from r, in archive order, while the decoded tar stays
// within limit bytes; a larger tar or any other kind of member is an error.
func Each(r io.Reader, limit int64, fn func(name string, mode int64, data io.Reader) error) error {
	br := bufio.NewReader(r)
	head, _ := br.Peek(4)
	var dec io.Reader
	switch {
	case len(head) >= 4 && binary.LittleEndian.Uint32(head) == zstdMagic:
		dec = &zstdReader{r: br}
	case len(head) >= 2 && head[0] == 0x1f && head[1] == 0x8b:
		zr, err := gzip.NewReader(br)
		if err != nil {
			return err
		}
		dec = zr
	default:
		return unsupported("neither zstd nor gzip")
	}
	tr := tar.NewReader(&capped{r: dec, left: limit})
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			continue
		case tar.TypeReg:
		default:
			return fmt.Errorf("member %q is not a regular file: %w", h.Name, ErrUnsupported)
		}
		if err := fn(h.Name, h.Mode, tr); err != nil {
			return err
		}
	}
}

// Unpack reads the regular files of a zstd or gzip tar in archive order; any other kind of member is an error.
func Unpack(body []byte) ([]Member, error) {
	var out []Member
	err := Each(bytes.NewReader(body), MaxArtifact, func(name string, mode int64, data io.Reader) error {
		b, err := io.ReadAll(data)
		out = append(out, Member{Name: name, Mode: mode, Data: b})
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
