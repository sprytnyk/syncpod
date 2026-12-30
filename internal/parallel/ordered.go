package parallel

import (
	"context"
	"iter"
	"runtime"
	"sync"
)

func Ordered[T any](ctx context.Context, count int, read func(int) (T, error)) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		type result struct {
			value T
			err   error
		}
		workers := min(4, runtime.GOMAXPROCS(0), count)
		streams := make([]chan result, workers)
		var readers sync.WaitGroup
		ctx, cancel := context.WithCancel(ctx)
		defer func() {
			cancel()
			readers.Wait()
		}()
		for worker := range workers {
			streams[worker] = make(chan result, 1)
			readers.Go(func() {
				for i := worker; i < count && ctx.Err() == nil; i += workers {
					value, err := read(i)
					select {
					case streams[worker] <- result{value, err}:
					case <-ctx.Done():
						return
					}
				}
			})
		}
		for i := range count {
			select {
			case next := <-streams[i%workers]:
				if ctx.Err() != nil || !yield(next.value, next.err) {
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}
}
