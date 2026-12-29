package repository

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"syncpod/internal/service"
)

type OpenBackend func(source, device *os.Root) (service.Backend, error)

type Backends struct {
	ITunesDB OpenBackend
	Shuffle  OpenBackend
}

type repository struct {
	service.Backend
	source, dir *os.Root
	lock        *os.File
}

var errAlreadyRunning = errors.New("already running")

func lockRun() (*os.File, error) {
	name := "syncpod.lock"
	if uid := os.Getuid(); uid >= 0 {
		name = fmt.Sprintf("syncpod-%d.lock", uid)
	}
	path := filepath.Join(os.TempDir(), name)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|lockFlags, 0600)
	if err != nil {
		return nil, err
	}
	if err := tryLock(file); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func (b Backends) Open(source, target string, checking func() error) (service.Repository, error) {
	return b.open(source, target, localDevices.selectDevice, checking)
}

func (b Backends) open(source, target string, open func(string) (*os.Root, error), checking func() error) (_ service.Repository, err error) {
	lock, err := lockRun()
	if err != nil {
		return nil, err
	}
	repo := &repository{lock: lock}
	defer func() {
		if err != nil {
			repo.Close()
		}
	}()
	if source != "" {
		repo.source, err = os.OpenRoot(source)
		if err != nil {
			return nil, err
		}
	}
	dir, err := open(target)
	if err != nil {
		return nil, err
	}
	repo.dir = dir
	if checking != nil {
		if err := checking(); err != nil {
			return nil, err
		}
	}
	if repo.source != nil {
		if err := checkPendingClear(dir); err != nil {
			return nil, err
		}
	}
	repo.Backend, err = b.openBackend(repo.source, dir)
	if err != nil {
		return nil, err
	}
	return repo, nil
}

func (b Backends) openBackend(source, dir *os.Root) (service.Backend, error) {
	_, err := dir.Lstat(playbackPath)
	if err == nil {
		if b.Shuffle == nil {
			return nil, errors.New("iPod shuffle requires iTunesSD support")
		}
		return b.Shuffle(source, dir)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if b.ITunesDB == nil {
		return nil, errors.New("no iTunesDB backend configured")
	}
	return b.ITunesDB(source, dir)
}

func (r *repository) Close() error {
	var err error
	if r.source != nil {
		err = r.source.Close()
	}
	if r.dir != nil {
		err = errors.Join(err, r.dir.Close())
	}
	return errors.Join(err, r.lock.Close())
}

func (r *repository) Name() string {
	return r.dir.Name()
}

func (r *repository) releaseDevice(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	opened, err := r.dir.Stat(".")
	if err != nil {
		return err
	}
	current, err := os.Stat(r.Name())
	if err != nil {
		return err
	}
	if !os.SameFile(opened, current) {
		return errors.New("iPod mount changed")
	}
	err = r.dir.Close()
	r.dir = nil
	return err
}

func checkPendingClear(dir *os.Root) error {
	_, err := dir.Lstat(clearPending)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.New("music cleanup stopped. Run 'syncpod clear' on this iPod first")
}
