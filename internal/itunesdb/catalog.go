package itunesdb

import "errors"

type catalogKey struct{ name, artist string }
type catalog struct {
	s    *section
	ids  map[catalogKey]int
	last int
}

func readCatalog(s *section) (*catalog, error) {
	if s == nil {
		return &catalog{}, nil
	}
	c := &catalog{s: s, ids: map[catalogKey]int{}}
	for _, r := range s.items {
		props, rest, err := records(r.body(), "mhod", r.num(12), 16)
		if err != nil || len(rest) > 0 {
			return nil, errors.New("invalid artist or album")
		}
		var key catalogKey
		for _, p := range props {
			switch p.kind() {
			case 200, 300:
				key.name, err = p.text()
			case 201:
				key.artist, err = p.text()
			}
			if err != nil {
				return nil, err
			}
		}
		id := r.num(16)
		c.last = max(c.last, id)
		c.ids[key] = id
	}
	return c, nil
}

func (c *catalog) include(key catalogKey) int {
	if c.ids == nil {
		return 0
	}
	if id, ok := c.ids[key]; ok {
		return id
	}
	c.last++
	c.ids[key] = c.last
	if c.s == nil {
		return c.last
	}
	var r record
	if c.s.raw.kind() == 4 {
		r = newRecord("mhia", 88)
		r.put(12, 2)
		r = append(r, textRecord(200, key.name)...)
		r = append(r, textRecord(201, key.artist)...)
	} else {
		r = newRecord("mhii", 80)
		r.put(12, 1)
		r = append(r, textRecord(300, key.name)...)
	}
	r.put(16, c.last)
	randomID(r, 20)
	r.put(28, 2)
	c.s.items = append(c.s.items, r.complete())
	return c.last
}
