package main

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// Check the actual open file before handing it to the logger or a child.
// O_NONBLOCK prevents a FIFO substituted after Stat from hanging startup.
func openLog(path string, inputs ...string) (*os.File, error) {
	info, err := os.Stat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if info != nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("log %q must be a regular file", path)
	}
	var protected []os.FileInfo
	for _, name := range inputs {
		if name == "" {
			continue
		}
		input, err := os.Stat(name)
		if err != nil {
			return nil, err
		}
		protected = append(protected, input)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0600)
	if err != nil {
		return nil, err
	}
	actual, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !actual.Mode().IsRegular() {
		f.Close()
		return nil, fmt.Errorf("log %q must be a regular file", path)
	}
	for _, input := range protected {
		if os.SameFile(actual, input) {
			f.Close()
			return nil, fmt.Errorf("log file conflicts with configuration or key file: %s", path)
		}
	}
	return f, nil
}
