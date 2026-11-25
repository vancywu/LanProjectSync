package engine

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

const maxOperationLine = 32 * 1024 * 1024

type operationIndex struct {
	file       *os.File
	offsets    []int64
	ends       []int64
	legacy     []Intent
	bulkIntent bool
	fileSize   int64
}

func (index *operationIndex) Len() int {
	if index == nil {
		return 0
	}
	if index.legacy != nil {
		return len(index.legacy)
	}
	return len(index.offsets)
}

func (index *operationIndex) Close() {
	if index != nil && index.file != nil {
		_ = index.file.Close()
	}
}

func (index *operationIndex) At(i int) (Intent, error) {
	if index == nil || i < 0 || i >= index.Len() {
		return Intent{}, fmt.Errorf("恢复记录无效")
	}
	if index.legacy != nil {
		return index.legacy[i], nil
	}
	start := index.offsets[i]
	end := index.ends[i]
	if end < start || end-start > maxOperationLine {
		return Intent{}, fmt.Errorf("恢复记录过大")
	}
	line := make([]byte, end-start)
	if _, err := index.file.ReadAt(line, start); err != nil && err != io.EOF {
		return Intent{}, err
	}
	var intent Intent
	if err := json.Unmarshal(line, &intent); err != nil {
		return Intent{}, err
	}
	return intent, nil
}

func openOperationIndex(path string, plan Plan, journal []byte, format int, bulk string) (*operationIndex, error) {
	file, err := os.Open(path)
	if os.IsNotExist(err) && format < 2 {
		var legacy struct {
			Applied []Action `json:"applied"`
			Parents []string `json:"created_parents"`
		}
		if json.Unmarshal(journal, &legacy) != nil {
			return nil, fmt.Errorf("恢复记录无效")
		}
		lookup := make(map[string]int, len(plan.Actions))
		for i, action := range plan.Actions {
			lookup[action.Op+"\x00"+action.Path] = i
		}
		index := &operationIndex{legacy: make([]Intent, 0, len(legacy.Applied))}
		for i, action := range legacy.Applied {
			position, ok := lookup[action.Op+"\x00"+action.Path]
			if !ok {
				return nil, fmt.Errorf("恢复记录无效")
			}
			intent := Intent{Action: position}
			if i == 0 {
				intent.Parents = legacy.Parents
			}
			index.legacy = append(index.legacy, intent)
		}
		return index, nil
	}
	if err != nil {
		return nil, err
	}
	index := &operationIndex{file: file, offsets: make([]int64, 0), ends: make([]int64, 0)}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	index.fileSize = info.Size()
	reader := bufio.NewReader(file)
	offset := int64(0)
	lastGood := int64(0)
	lastAction := -1
	for {
		lineStart := offset
		line, readErr := reader.ReadBytes('\n')
		if readErr != nil && readErr != io.EOF {
			file.Close()
			return nil, readErr
		}
		if len(line) == 0 && readErr == io.EOF {
			break
		}
		if len(line) > maxOperationLine+2 {
			file.Close()
			return nil, fmt.Errorf("恢复记录过大")
		}
		offset += int64(len(line))
		terminated := len(line) > 0 && line[len(line)-1] == '\n'
		if terminated {
			line = line[:len(line)-1]
		}
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		if len(line) == 0 {
			if terminated {
				lastGood = offset
			}
			if readErr == io.EOF {
				break
			}
			continue
		}
		var intent Intent
		if err := json.Unmarshal(line, &intent); err != nil {
			if !terminated && readErr == io.EOF {
				// A power loss can leave the last intent without its newline. The
				// writer flushes and syncs a whole group before applying it, so a
				// torn tail is an unexecuted intent. Drop only that tail; never
				// discard a complete record in the middle of the journal.
				if truncErr := file.Close(); truncErr != nil {
					return nil, truncErr
				}
				if truncErr := os.Truncate(path, lastGood); truncErr != nil {
					return nil, fmt.Errorf("恢复记录尾部不完整且无法修复：%w", truncErr)
				}
				file, err = os.Open(path)
				if err != nil {
					return nil, err
				}
				index.file = file
				index.fileSize = lastGood
				offset = lastGood
				break
			}
			file.Close()
			return nil, fmt.Errorf("恢复记录无效")
		}
		if intent.Action < -1 || intent.Action >= len(plan.Actions) || (intent.Action == -1 && (bulk == "" || len(intent.Parents) > 0)) || (bulk != "" && intent.Action >= 0) {
			file.Close()
			return nil, fmt.Errorf("恢复记录无效")
		}
		for _, parent := range intent.Parents {
			if _, err := Relative(parent); err != nil || intent.Action < 0 || !strings.HasPrefix(plan.Actions[intent.Action].Path, parent+"/") {
				file.Close()
				return nil, fmt.Errorf("恢复目录记录无效")
			}
		}
		if intent.Action == -1 {
			index.bulkIntent = true
		}
		if format >= 3 {
			if bulk != "" {
				if intent.Action != -1 || len(index.offsets) != 0 {
					file.Close()
					return nil, fmt.Errorf("恢复记录无效")
				}
			} else if intent.Action <= lastAction {
				file.Close()
				return nil, fmt.Errorf("恢复记录顺序无效")
			}
		}
		lastAction = intent.Action
		index.offsets = append(index.offsets, lineStart)
		index.ends = append(index.ends, lineStart+int64(len(line)))
		lastGood = offset
		if readErr == io.EOF {
			break
		}
	}
	if offset != index.fileSize {
		// Only possible when a complete trailing record was followed by junk
		// that was not consumed above; treat it as corruption.
		file.Close()
		return nil, fmt.Errorf("恢复记录格式不完整")
	}
	return index, nil
}
