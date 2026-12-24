package manazashi

import (
	"errors"
	"io/fs"
	"runtime"
	"sync"

	codesymbols "github.com/katsyoshi/manazashi/internal/symbols"
)

var errScanStopped = errors.New("file scan stopped")

type scanJob struct {
	path   string
	info   fs.FileInfo
	result chan scanResult
}

type scanResult struct {
	index fileIndex
	err   error
}

// scanOrdered scans files concurrently and calls emit sequentially in walk
// order, so generated rows do not depend on worker scheduling. Each worker owns
// its extractor because Tree-sitter parsers cannot be shared. The pending queue
// bounds how many completed file indexes are held in memory.
func scanOrdered(root string, config buildConfig, walk func(func(string, fs.FileInfo) error) error, emit func(fileIndex, error) error) error {
	workers := runtime.GOMAXPROCS(0)
	jobs := make(chan scanJob, workers)
	pending := make(chan chan scanResult, workers*4)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			extractor := codesymbols.NewExtractor()
			defer extractor.Close()
			for job := range jobs {
				index, err := scanFileIndexWithExtractor(root, job.path, job.info, config, extractor)
				job.result <- scanResult{index, err}
			}
		}()
	}
	walkErr := make(chan error, 1)
	go func() {
		defer close(pending)
		defer close(jobs)
		walkErr <- walk(func(path string, info fs.FileInfo) error {
			result := make(chan scanResult, 1)
			select {
			case pending <- result:
			case <-stop:
				return errScanStopped
			}
			jobs <- scanJob{path, info, result}
			return nil
		})
	}()
	var emitErr error
	for result := range pending {
		scanned := <-result
		if emitErr != nil {
			continue
		}
		if emitErr = emit(scanned.index, scanned.err); emitErr != nil {
			close(stop)
		}
	}
	wg.Wait()
	if emitErr != nil {
		return emitErr
	}
	return <-walkErr
}
