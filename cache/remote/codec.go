// Package remote speaks the Turborepo remote cache HTTP API: a client, a self-hosted server, the artifact archive and a tier
// that puts the client behind the local cache.
package remote

import (
	"archive/tar"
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

func decodeZstd(data []byte) ([]byte, error) {
	var out []byte
	for len(data) > 0 {
		if len(data) < 6 || binary.LittleEndian.Uint32(data) != zstdMagic {
			return nil, fmt.Errorf("zstd frame: %w", ErrUnsupported)
		}
		fhd := data[4]
		data = data[5:]
		if fhd&0x08 != 0 || fhd&0x03 != 0 {
			return nil, fmt.Errorf("zstd dictionary or reserved bit: %w", ErrUnsupported)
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
		if len(data) < skip {
			return nil, fmt.Errorf("zstd header: %w", ErrUnsupported)
		}
		data = data[skip:]
		for last := false; !last; {
			if len(data) < 3 {
				return nil, fmt.Errorf("zstd block header: %w", ErrUnsupported)
			}
			head := uint32(data[0]) | uint32(data[1])<<8 | uint32(data[2])<<16
			data = data[3:]
			last = head&1 == 1
			size := int(head >> 3)
			switch (head >> 1) & 3 {
			case 0:
				if len(data) < size {
					return nil, fmt.Errorf("zstd raw block: %w", ErrUnsupported)
				}
				out = append(out, data[:size]...)
				data = data[size:]
			case 1:
				if len(data) < 1 || len(out)+size > MaxArtifact {
					return nil, fmt.Errorf("zstd rle block: %w", ErrUnsupported)
				}
				out = append(out, bytes.Repeat(data[:1], size)...)
				data = data[1:]
			default:
				return nil, fmt.Errorf("zstd compressed block (this build reads only stored blocks): %w", ErrUnsupported)
			}
			if len(out) > MaxArtifact {
				return nil, fmt.Errorf("archive over %d bytes: %w", MaxArtifact, ErrUnsupported)
			}
		}
		if fhd&0x04 != 0 {
			if len(data) < 4 {
				return nil, fmt.Errorf("zstd checksum: %w", ErrUnsupported)
			}
			data = data[4:]
		}
	}
	return out, nil
}

func decompress(body []byte) ([]byte, error) {
	switch {
	case len(body) >= 4 && binary.LittleEndian.Uint32(body) == zstdMagic:
		return decodeZstd(body)
	case len(body) >= 2 && body[0] == 0x1f && body[1] == 0x8b:
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		out, err := io.ReadAll(io.LimitReader(zr, MaxArtifact+1))
		if err == nil && len(out) > MaxArtifact {
			err = fmt.Errorf("archive over %d bytes: %w", MaxArtifact, ErrUnsupported)
		}
		return out, err
	}
	return nil, fmt.Errorf("neither zstd nor gzip: %w", ErrUnsupported)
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

// Unpack reads the regular files of a zstd or gzip tar in archive order; any other kind of member is an error.
func Unpack(body []byte) ([]Member, error) {
	raw, err := decompress(body)
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(bytes.NewReader(raw))
	var out []Member
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			continue
		case tar.TypeReg:
		default:
			return nil, fmt.Errorf("member %q is not a regular file: %w", h.Name, ErrUnsupported)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}
		out = append(out, Member{Name: h.Name, Mode: h.Mode, Data: data})
	}
}
