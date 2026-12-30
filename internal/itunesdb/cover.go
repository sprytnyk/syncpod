package itunesdb

import (
	"errors"
	"fmt"
	"math"
	"slices"
)

type Cover struct {
	Track, Size, Slot int
}

type ThumbnailFormat struct {
	ID, Side int
}

func VideoFormats() [2]ThumbnailFormat {
	return [2]ThumbnailFormat{{1028, 100}, {1029, 200}}
}

func (f ThumbnailFormat) Filename() string { return fmt.Sprintf("F%d_1.ithmb", f.ID) }
func (f ThumbnailFormat) Size() int        { return f.Side * f.Side * 2 }

func (db *Database) VideoLayout() bool { return db.extended && !db.shuffle }

func (db *Database) MissingArtwork(i int) bool {
	track := db.sections[1].items[i]
	return track[164] != 1 && track.num(352) == 0
}

func emptyArtwork() record {
	root := newRecord("mhfd", 132)
	root.put(16, 6)
	root.put(20, 3)
	root.put(28, 100)
	randomID(root, 32)
	randomID(root, 40)
	randomID(root, 60)
	for i, tag := range []string{"mhli", "mhla", "mhlf"} {
		set := newRecord("mhsd", 96)
		set.put(12, i+1)
		list := newRecord(tag, 92)
		if tag == "mhlf" {
			formats := VideoFormats()
			list.put(8, len(formats))
			for _, format := range formats {
				f := newRecord("mhif", 124)
				f.put(16, format.ID)
				f.put(20, format.Size())
				list = append(list, f.complete()...)
			}
		}
		set = append(set, list...)
		root = append(root, set.complete()...)
	}
	return root.complete()
}

func (f ThumbnailFormat) reference(offset int) record {
	name := newRecord("mhod", 24)
	name.put(12, 3)
	filename := ":" + f.Filename()
	name = append(name, make([]byte, 12+2*len(filename))...)
	name.put(24, 2*len(filename))
	name.put(28, 2)
	for i := range filename {
		name[36+2*i] = filename[i]
	}
	thumb := newRecord("mhni", 76)
	thumb.put(12, 1)
	thumb.put(16, f.ID)
	thumb.put(20, offset)
	thumb.put(24, f.Size())
	thumb.put(32, f.Side|f.Side<<16)
	thumb.put(40, f.Size())
	thumb = append(thumb, name.complete()...)
	prop := newRecord("mhod", 24)
	prop.put(12, 2)
	prop = append(prop, thumb.complete()...)
	return prop.complete()
}

func imageRecord(id int, persistentID uint64, cover Cover, sizes map[int]int) record {
	item := newRecord("mhii", 152)
	item.put(12, 3)
	item.put(16, id)
	le.PutUint64(item[20:], persistentID)
	item.put(48, cover.Size+1)
	item.put(56, 1)
	item.put(60, 1)
	const quietNaN = 0x7ff8000000000000
	le.PutUint64(item[72:], quietNaN)
	le.PutUint64(item[80:], quietNaN)
	for _, format := range VideoFormats() {
		offset := sizes[format.ID] + cover.Slot*format.Size()
		item = append(item, format.reference(offset)...)
	}
	label := newRecord("mhod", 24)
	label.put(12, 6)
	info := newRecord("mhaf", 96)
	info.put(8, 60)
	label = append(label, info...)
	item = append(item, label.complete()...)
	return item.complete()
}

func LinkArtwork(metadata, original []byte, covers []Cover) ([]byte, map[int]int, error) {
	db, err := Parse(metadata)
	if err != nil {
		return nil, nil, err
	}
	if original == nil {
		original = emptyArtwork()
	}
	art, err := parseArtwork(original)
	if err != nil {
		return nil, nil, err
	}
	next := art.next
	if next+len(covers) > math.MaxUint32 {
		return nil, nil, errors.New("no artwork IDs available")
	}
	maxSlots := math.MaxUint32
	for _, format := range VideoFormats() {
		maxSlots = min(maxSlots, (math.MaxUint32-art.sizes[format.ID])/format.Size())
	}
	updated := slices.Clone(art.images)
	slots := 0
	for _, cover := range covers {
		if cover.Track < 0 || cover.Track >= len(db.Tracks) || !db.MissingArtwork(cover.Track) || cover.Size <= 0 {
			return nil, nil, errors.New("invalid artwork target")
		}
		if cover.Slot < 0 || cover.Slot > slots {
			return nil, nil, errors.New("invalid thumbnail slot")
		}
		slots = max(slots, cover.Slot+1)
		if slots > maxSlots {
			return nil, nil, errors.New("thumbnail file too large")
		}
		track := db.sections[1].items[cover.Track]
		le.PutUint16(track[124:], 1)
		track.put(128, cover.Size)
		track[164] = 1
		track.put(352, next)
		updated = append(updated, imageRecord(next, db.Tracks[cover.Track].PersistentID, cover, art.sizes)...)
		next++
	}
	updated.body().put(8, art.images.body().num(8)+len(covers))
	out := slices.Concat(art.root.header(), updated.complete(), art.albums, art.formats)
	out.put(28, next)
	if len(out.header()) > 48 {
		out[48] = 2
	}
	if _, err := parseArtwork(out.complete()); err != nil {
		return nil, nil, err
	}
	return out, art.sizes, nil
}
