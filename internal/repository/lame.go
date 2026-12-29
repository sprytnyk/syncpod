package repository

import (
	"encoding/binary"

	"syncpod/internal/music"
)

type lameTag struct {
	frames, delay, padding int
}

func readLAME(frame []byte, perFrame int) lameTag {
	if len(frame) < 4 {
		return lameTag{}
	}
	mono := frame[3]>>6 == 3
	offset := 36
	if perFrame == 576 && mono {
		offset = 13
	} else if perFrame == 576 || mono {
		offset = 21
	}
	if len(frame) < offset+12 {
		return lameTag{}
	}
	xing := frame[offset:]
	if string(xing[:4]) != "Xing" && string(xing[:4]) != "Info" {
		return lameTag{}
	}
	flags := binary.BigEndian.Uint32(xing[4:])
	if flags&1 == 0 || flags > 15 {
		return lameTag{}
	}
	start := 8
	for bit, size := range [...]int{4, 4, 100, 4} {
		if flags&(1<<bit) != 0 {
			start += size
		}
	}
	if len(xing) < start+24 || string(xing[start:start+4]) != "LAME" {
		return lameTag{}
	}
	b := xing[start+21:]
	delay := int(b[0])<<4 | int(b[1])>>4
	padding := int(b[1]&15)<<8 | int(b[2])
	if delay == 0 && padding == 0 {
		return lameTag{}
	}
	return lameTag{
		frames:  int(binary.BigEndian.Uint32(xing[8:])) + 1,
		delay:   delay,
		padding: padding + perFrame,
	}
}

func (tag lameTag) gapless(frames, samples int) music.Gapless {
	playable := samples - tag.delay - tag.padding
	if tag.frames != frames || playable <= 0 {
		return music.Gapless{}
	}
	return music.Gapless{Delay: tag.delay, Padding: tag.padding, Samples: uint64(playable)}
}
