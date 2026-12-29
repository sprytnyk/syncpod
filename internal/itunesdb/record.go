package itunesdb

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"unicode/utf16"
	"unicode/utf8"
)

var le = binary.LittleEndian

type record []byte

func (r record) validList(tag string) bool {
	return len(r) >= 12 && string(r[:4]) == tag && r.num(4) >= 12 && r.num(4) <= len(r)
}

func (r record) num(at int) int   { return int(le.Uint32(r[at:])) }
func (r record) put(at, n int)    { le.PutUint32(r[at:], uint32(n)) }
func (r record) header() record   { return r[:r.num(4):r.num(4)] }
func (r record) body() record     { return r[r.num(4):] }
func (r record) kind() int        { return r.num(12) }
func (r record) complete() record { r.put(8, len(r)); return r }

func newRecord(name string, size int) record {
	r := make(record, size)
	copy(r, name)
	r.put(4, size)
	return r
}

func take(data record, name string, minimum int) (record, record, error) {
	if len(data) >= 12 && string(data[:4]) == name {
		h, n := data.num(4), data.num(8)
		if h >= minimum && n >= h && n <= len(data) {
			return data[:n:n], data[n:], nil
		}
	}
	return nil, nil, fmt.Errorf("invalid or truncated %s record", name)
}

func records(data record, name string, count, minimum int) ([]record, record, error) {
	var out []record
	for range count {
		r, rest, err := take(data, name, minimum)
		if err != nil {
			return nil, nil, err
		}
		out = append(out, r)
		data = rest
	}
	return out, data, nil
}

func textRecord(kind int, s string) record {
	units := utf16.Encode([]rune(s))
	r := newRecord("mhod", 24)
	r = append(r, make([]byte, 16+2*len(units))...)
	r.put(12, kind)
	r.put(24, 1)
	r.put(28, len(units)*2)
	r.put(32, 1)
	for i, u := range units {
		le.PutUint16(r[40+i*2:], u)
	}
	return r.complete()
}

func (r record) text() (string, error) {
	data := r.body()
	if len(data) < 16 || data.num(4) > len(data)-16 {
		return "", errors.New("bad string length")
	}
	b := data[16 : 16+data.num(4)]
	switch data.num(0) {
	case 1:
		if len(b)%2 == 0 {
			units := make([]uint16, len(b)/2)
			for i := range units {
				units[i] = le.Uint16(b[i*2:])
			}
			return string(utf16.Decode(units)), nil
		}
	case 2:
		if utf8.Valid(b) {
			return string(b), nil
		}
	}
	return "", fmt.Errorf("%w iTunesDB string encoding", ErrUnsupported)
}

func randomID(r record, at int) uint64 {
	rand.Read(r[at : at+8])
	return le.Uint64(r[at:])
}
