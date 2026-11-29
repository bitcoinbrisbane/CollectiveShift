package webauthn

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// A minimal CBOR (RFC 8949) decoder covering what WebAuthn attestation objects and COSE keys
// use: unsigned/negative ints, byte and text strings, arrays, maps, simple values. Indefinite
// lengths, tags and floats are rejected; they don't appear in "none"/"packed" passkey responses
// except tags, which we don't need.

var errCBOR = errors.New("webauthn: malformed CBOR")

const maxCBORDepth = 16

type cborDecoder struct {
	b []byte
	i int
}

// decodeCBOR decodes one item and returns it with the number of bytes consumed.
// Maps decode to map[any]any with int64 or string keys.
func decodeCBOR(b []byte) (any, int, error) {
	d := &cborDecoder{b: b}
	v, err := d.item(0)
	return v, d.i, err
}

func (d *cborDecoder) head() (major byte, arg uint64, err error) {
	if d.i >= len(d.b) {
		return 0, 0, errCBOR
	}
	ib := d.b[d.i]
	d.i++
	major, info := ib>>5, ib&0x1f
	switch {
	case info < 24:
		return major, uint64(info), nil
	case info == 24:
		if d.i+1 > len(d.b) {
			return 0, 0, errCBOR
		}
		arg = uint64(d.b[d.i])
		d.i++
	case info == 25:
		if d.i+2 > len(d.b) {
			return 0, 0, errCBOR
		}
		arg = uint64(binary.BigEndian.Uint16(d.b[d.i:]))
		d.i += 2
	case info == 26:
		if d.i+4 > len(d.b) {
			return 0, 0, errCBOR
		}
		arg = uint64(binary.BigEndian.Uint32(d.b[d.i:]))
		d.i += 4
	case info == 27:
		if d.i+8 > len(d.b) {
			return 0, 0, errCBOR
		}
		arg = binary.BigEndian.Uint64(d.b[d.i:])
		d.i += 8
	default:
		return 0, 0, fmt.Errorf("%w: unsupported length encoding", errCBOR)
	}
	return major, arg, nil
}

func (d *cborDecoder) bytes(n uint64) ([]byte, error) {
	if n > uint64(len(d.b)-d.i) {
		return nil, errCBOR
	}
	out := d.b[d.i : d.i+int(n)]
	d.i += int(n)
	return out, nil
}

func (d *cborDecoder) item(depth int) (any, error) {
	if depth > maxCBORDepth {
		return nil, fmt.Errorf("%w: too deep", errCBOR)
	}
	major, arg, err := d.head()
	if err != nil {
		return nil, err
	}
	switch major {
	case 0:
		if arg > 1<<63-1 {
			return nil, errCBOR
		}
		return int64(arg), nil
	case 1:
		if arg > 1<<63-1 {
			return nil, errCBOR
		}
		return -1 - int64(arg), nil
	case 2:
		b, err := d.bytes(arg)
		if err != nil {
			return nil, err
		}
		return append([]byte(nil), b...), nil
	case 3:
		b, err := d.bytes(arg)
		return string(b), err
	case 4:
		if arg > uint64(len(d.b)) {
			return nil, errCBOR
		}
		out := make([]any, 0, arg)
		for k := uint64(0); k < arg; k++ {
			v, err := d.item(depth + 1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case 5:
		if arg > uint64(len(d.b)) {
			return nil, errCBOR
		}
		out := make(map[any]any, arg)
		for k := uint64(0); k < arg; k++ {
			key, err := d.item(depth + 1)
			if err != nil {
				return nil, err
			}
			switch key.(type) {
			case int64, string:
			default:
				return nil, fmt.Errorf("%w: unsupported map key", errCBOR)
			}
			v, err := d.item(depth + 1)
			if err != nil {
				return nil, err
			}
			out[key] = v
		}
		return out, nil
	case 7:
		switch arg {
		case 20:
			return false, nil
		case 21:
			return true, nil
		case 22, 23:
			return nil, nil
		}
	}
	return nil, fmt.Errorf("%w: unsupported major type %d", errCBOR, major)
}
