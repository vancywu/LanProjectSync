package agentapi

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
)

const (
	maxRequest  = 256 << 10
	maxResponse = 1 << 20
)

func readFrame(r io.Reader, limit uint32, value any) error {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(header[:])
	if n == 0 || n > limit {
		return fmt.Errorf("invalid frame length: %d", n)
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return err
	}
	return json.Unmarshal(body, value)
}

func writeFrame(w io.Writer, limit int, value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(body) > limit {
		return fmt.Errorf("frame exceeds %d bytes", limit)
	}
	frame := binary.BigEndian.AppendUint32(make([]byte, 0, 4+len(body)), uint32(len(body)))
	_, err = w.Write(append(frame, body...))
	return err
}
