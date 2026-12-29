package itunesdb

import (
	"errors"
	"slices"
)

func (p playlist) title() (string, error) {
	var title record
	for _, prop := range p.props {
		if prop.kind() != 1 {
			continue
		}
		if title != nil {
			return "", errors.New("multiple playlist titles")
		}
		title = prop
	}
	if title == nil {
		return "", errors.New("missing playlist title")
	}
	return title.text()
}

func ReadDeviceName(data []byte, shuffle bool) (string, error) {
	db, err := parseDatabase(data, shuffle)
	if err != nil {
		return "", err
	}
	return db.DeviceName()
}

func (db *Database) DeviceName() (string, error) {
	var name string
	for kind, s := range db.playlistSections {
		text, err := s.master.title()
		if err != nil {
			return "", err
		}
		if kind == 3 && name != text {
			return "", errors.New("master playlist titles disagree")
		}
		name = text
	}
	return name, nil
}

func (original *Database) Rename(name string) ([]byte, error) {
	db := original.clone()
	title := textRecord(1, name)
	for _, s := range db.playlistSections {
		p := s.master
		if _, err := p.title(); err != nil {
			return nil, err
		}
		r := slices.Clone(s.items[p.index].header())
		for _, prop := range p.props {
			if prop.kind() == 1 {
				prop = title
			}
			r = append(r, prop...)
		}
		for _, entry := range p.entries {
			r = append(r, entry...)
		}
		s.items[p.index] = r.complete()
	}
	return original.renderUpdate(db, original.Tracks)
}
