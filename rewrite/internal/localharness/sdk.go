package localharness

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"strconv"
	"sync"
	"time"
)

type rpcMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

type sdkProcess struct {
	cmd     *exec.Cmd
	in      io.WriteCloser
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	close   sync.Once
	sendMu  sync.Mutex
	mu      sync.Mutex
	pending map[int]chan rpcMessage
	nextID  int
	approve func(context.Context, string, string) bool
}

func startSDK(ctx context.Context, cmd *exec.Cmd, approve func(context.Context, string, string) bool) (*sdkProcess, error) {
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return nil, err
	}
	approvalCtx, cancel := context.WithCancel(ctx)
	process := &sdkProcess{
		cmd: cmd, in: in, ctx: approvalCtx, cancel: cancel, done: make(chan struct{}),
		pending: make(map[int]chan rpcMessage), approve: approve,
	}
	go process.read(out)
	return process, nil
}

func (s *sdkProcess) read(out io.Reader) {
	defer close(s.done)
	defer s.cancel()
	scanner := bufio.NewScanner(out)
	scanner.Buffer(make([]byte, 64<<10), 16<<20)
	for scanner.Scan() {
		var msg rpcMessage
		if json.Unmarshal(scanner.Bytes(), &msg) != nil || len(msg.ID) == 0 {
			continue
		}
		if msg.Method != "" {
			go s.answer(msg)
			continue
		}
		id, err := strconv.Atoi(string(msg.ID))
		if err != nil {
			continue
		}
		s.mu.Lock()
		if waiter := s.pending[id]; waiter != nil {
			waiter <- msg
			delete(s.pending, id)
		}
		s.mu.Unlock()
	}
	if scanner.Err() != nil {
		_ = s.cmd.Process.Kill()
	}
	_ = s.cmd.Wait()
}

func (s *sdkProcess) answer(msg rpcMessage) {
	response := map[string]any{"jsonrpc": "2.0", "id": msg.ID}
	if msg.Method == "approval/request" {
		var request struct {
			Tool   string `json:"toolName"`
			Reason string `json:"reason"`
		}
		outcome := "rejected"
		if json.Unmarshal(msg.Params, &request) == nil && s.approve(s.ctx, request.Tool, request.Reason) {
			outcome = "allowed-once"
		}
		response["result"] = map[string]string{"outcome": outcome}
	} else {
		response["error"] = map[string]any{"code": -32601, "message": "Unsupported SDK request"}
	}
	_ = s.write(response)
}

func (s *sdkProcess) call(ctx context.Context, method string, params any, out any) error {
	s.mu.Lock()
	s.nextID++
	id := s.nextID
	waiter := make(chan rpcMessage, 1)
	s.pending[id] = waiter
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
	}()

	if err := s.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.done:
		return errors.New("DeepSeek Harness 已退出")
	case result := <-waiter:
		if result.Error != nil {
			return errors.New(result.Error.Message)
		}
		if out != nil {
			return json.Unmarshal(result.Result, out)
		}
		return nil
	}
}

func (s *sdkProcess) write(message any) error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	return json.NewEncoder(s.in).Encode(message)
}

func (s *sdkProcess) shutdown() {
	s.close.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		watch := time.AfterFunc(2*time.Second, func() { _ = s.cmd.Process.Kill() })
		defer watch.Stop()
		_ = s.call(ctx, "shutdown", nil, nil)
		_ = s.in.Close()
		select {
		case <-s.done:
		case <-ctx.Done():
			_ = s.cmd.Process.Kill()
			<-s.done
		}
	})
}
