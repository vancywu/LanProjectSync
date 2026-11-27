package terminal

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
)

const (
	hostProtocolVersion  = 1
	termHostBinaryName   = "GeneralStore-TermHost.exe"
	maxHostRequestBytes  = 256 << 10
	maxHostResponseBytes = 4 << 20
)

type persistedSession struct {
	Version     int    `json:"version"`
	ID          string `json:"id"`
	Owner       string `json:"owner"`
	PipeName    string `json:"pipe_name,omitempty"`
	Token       string `json:"token,omitempty"`
	PID         uint32 `json:"pid,omitempty"`
	ProcessTime int64  `json:"process_time,omitempty"`
	HostDir     string `json:"host_dir,omitempty"`
	View        View   `json:"view"`
}

type hostBootstrap struct {
	Protocol int    `json:"protocol"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Project  string `json:"project,omitempty"`
	Dir      string `json:"dir,omitempty"`
	Shell    string `json:"shell"`
	Cwd      string `json:"cwd"`
	Cols     int    `json:"cols"`
	Rows     int    `json:"rows"`
	Created  int64  `json:"created"`
	PipeName string `json:"pipe_name"`
	Token    string `json:"token"`
}

type hostRequest struct {
	Protocol  int      `json:"protocol"`
	Token     string   `json:"token"`
	Op        string   `json:"op"`
	Command   *Command `json:"command,omitempty"`
	TimeoutMs int      `json:"timeout_ms,omitempty"`
}

type hostResponse struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	Reply *Reply `json:"reply,omitempty"`
	View  *View  `json:"view,omitempty"`
	PID   uint32 `json:"pid,omitempty"`
}

func writeHostFrame(w io.Writer, value any, maxBytes int) error {
	payload, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(payload) == 0 || len(payload) > maxBytes {
		return fmt.Errorf("终端宿主消息大小越界 (%d)", len(payload))
	}
	if len(payload) <= 64<<10 {
		frame := make([]byte, 4+len(payload))
		binary.BigEndian.PutUint32(frame[:4], uint32(len(payload)))
		copy(frame[4:], payload)
		return writeAllBytes(w, frame)
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(payload)))
	if err := writeAllBytes(w, hdr[:]); err != nil {
		return err
	}
	return writeAllBytes(w, payload)
}

func writeAllBytes(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		data = data[n:]
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}

func readHostFrame(r io.Reader, out any, maxBytes int) error {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return err
	}
	size := int(binary.BigEndian.Uint32(hdr[:]))
	if size <= 0 || size > maxBytes {
		return fmt.Errorf("终端宿主消息大小无效 (%d)", size)
	}
	buf := make([]byte, size)
	if _, err := io.ReadFull(r, buf); err != nil {
		return err
	}
	return json.Unmarshal(buf, out)
}
