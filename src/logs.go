package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

func tailFile(file *os.File, linesToKeep int) ([]string, error) {
	if linesToKeep <= 0 {
		return nil, nil
	}

	stat, err := file.Stat()
	if err != nil {
		return nil, err
	}

	size := stat.Size()
	buffer := make([]byte, 4096)
	position := size
	newlines := 0

	for position > 0 && newlines < linesToKeep+1 {
		readSize := int64(len(buffer))
		if position < readSize {
			readSize = position
		}

		position -= readSize
		if _, err := file.ReadAt(buffer[:readSize], position); err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}

		for i := readSize - 1; i >= 0; i-- {
			if buffer[i] == '\n' {
				newlines++
				if newlines >= linesToKeep+1 {
					break
				}
			}
		}
	}

	if _, err := file.Seek(position, io.SeekStart); err != nil {
		return nil, err
	}

	scanner := bufio.NewScanner(file)
	var lines []string
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" {
			lines = append(lines, line)
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, err
	}

	if len(lines) > linesToKeep {
		lines = lines[len(lines)-linesToKeep:]
	}

	return lines, nil
}

func followFile(file *os.File, out io.Writer, pollInterval time.Duration, sleep func(time.Duration)) error {
	if sleep == nil {
		sleep = time.Sleep
	}

	if _, err := file.Seek(0, io.SeekEnd); err != nil {
		return err
	}

	reader := bufio.NewReader(file)
	for {
		line, err := reader.ReadString('\n')
		switch {
		case err == nil:
			fmt.Fprintln(out, strings.TrimRight(line, "\n"))
		case errors.Is(err, io.EOF):
			sleep(pollInterval)
		default:
			return err
		}
	}
}
