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

func (db *Database) DeviceName() (string, error) {
	var name string
	for _, kind := range []int{2, 3} {
		s := db.sections[kind]
		if s == nil {
			continue
		}
		p, err := db.master(s)
		if err != nil {
			return "", err
		}
		text, err := p.title()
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
	for _, kind := range []int{2, 3} {
		s := db.sections[kind]
		if s == nil {
			continue
		}
		p, err := db.master(s)
		if err != nil {
			return nil, err
		}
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
	out, err := db.render()
	if err != nil {
		return nil, err
	}
	if err := original.verify(out, original.Tracks); err != nil {
		return nil, err
	}
	return out, nil
}
