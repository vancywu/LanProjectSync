package agentapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	controlFile     = "agent-control.json"
	protocolVersion = 1
	callTimeout     = 15 * time.Second
)

type endpoint struct {
	Version  int    `json:"version"`
	Instance string `json:"instance"`
	Address  string `json:"endpoint"`
}

type request struct {
	Instance string          `json:"instance"`
	Method   string          `json:"method"`
	Params   json.RawMessage `json:"params"`
}

type response struct {
	Data  json.RawMessage `json:"data,omitempty"`
	Error *Error          `json:"error,omitempty"`
}

// Session lives until the IPC connection closes. Individual requests have their own deadlines.
type Session struct{ context.Context }

type Handler func(context.Context, *Session, string, json.RawMessage) (any, error)

type Server struct {
	listener net.Listener
	control  string
	instance string
	handler  Handler
	ctx      context.Context
	cancel   context.CancelFunc
	cleanup  func()
	mu       sync.Mutex
	conns    map[net.Conn]struct{}
	work     sync.WaitGroup
	close    sync.Once
}

func Listen(data string, handler Handler) (*Server, error) {
	id := rand.Text()
	listener, cleanup, err := listenLocal(id)
	if err != nil {
		return nil, err
	}
	control := filepath.Join(data, controlFile)
	if err := storeEndpoint(control, endpoint{Version: protocolVersion, Instance: id, Address: listener.Addr().String()}); err != nil {
		listener.Close()
		cleanup()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{listener: listener, control: control, instance: id, handler: handler, ctx: ctx, cancel: cancel, cleanup: cleanup, conns: map[net.Conn]struct{}{}}
	s.work.Add(1)
	go s.serve()
	return s, nil
}

func (s *Server) serve() {
	defer s.work.Done()
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.ctx.Err() != nil {
			s.mu.Unlock()
			conn.Close()
			return
		}
		s.conns[conn] = struct{}{}
		s.work.Add(1)
		s.mu.Unlock()
		go s.serveConn(conn)
	}
}

func (s *Server) serveConn(conn net.Conn) {
	defer s.work.Done()
	ctx, endSession := context.WithCancel(s.ctx)
	session := &Session{Context: ctx}
	defer endSession()
	defer func() {
		conn.Close()
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
	}()
	for {
		var call request
		if readFrame(conn, maxRequest, &call) != nil {
			return
		}
		var reply response
		if call.Instance != s.instance {
			reply.Error = desktopRestarted()
		} else {
			callCtx, cancel := context.WithTimeout(ctx, callTimeout)
			result, err := s.handler(callCtx, session, call.Method, call.Params)
			cancel()
			if err == nil {
				reply.Data, err = json.Marshal(result)
			}
			if err != nil && !errors.As(err, &reply.Error) {
				reply.Error = &Error{Code: "QUERY_FAILED", Message: "GeneralStore 无法完成本次查询"}
			}
		}
		_ = conn.SetWriteDeadline(time.Now().Add(callTimeout))
		if writeFrame(conn, maxResponse, reply) != nil {
			return
		}
	}
}

func (s *Server) Close() {
	s.close.Do(func() {
		s.cancel()
		s.listener.Close()
		s.mu.Lock()
		for conn := range s.conns {
			conn.Close()
		}
		s.mu.Unlock()
		s.work.Wait()
		if candidate, err := loadEndpoint(s.control); err == nil && candidate.Instance == s.instance {
			_ = os.Remove(s.control)
		}
		s.cleanup()
	})
}

func storeEndpoint(name string, value endpoint) error {
	file, err := os.CreateTemp(filepath.Dir(name), ".agent-control-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	encodeErr := json.NewEncoder(file).Encode(value)
	if err := errors.Join(encodeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), name)
}

func loadEndpoint(name string) (endpoint, error) {
	var value endpoint
	raw, err := os.ReadFile(name)
	if err != nil {
		return value, err
	}
	if err := json.Unmarshal(raw, &value); err != nil {
		return value, err
	}
	if value.Version != protocolVersion || value.Instance == "" || value.Address == "" {
		return value, fmt.Errorf("invalid agent endpoint")
	}
	return value, nil
}

type Client struct {
	control  string
	mu       sync.Mutex
	conn     net.Conn
	instance string
}

func NewClient(data string) *Client {
	return &Client{control: filepath.Join(data, controlFile)}
}

func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.disconnect()
}

func (c *Client) disconnect() {
	if c.conn != nil {
		c.conn.Close()
		c.conn = nil
	}
}

func (c *Client) Call(ctx context.Context, method string, input, output any) error {
	params, err := json.Marshal(input)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.conn == nil {
		candidate, err := loadEndpoint(c.control)
		if err != nil {
			return desktopUnavailable()
		}
		if c.instance != "" && c.instance != candidate.Instance {
			c.instance = ""
			return desktopRestarted()
		}
		conn, err := dialLocal(ctx, candidate.Address)
		if err != nil {
			return desktopUnavailable()
		}
		c.conn, c.instance = conn, candidate.Instance
	}
	conn := c.conn
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	interrupt := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer func() {
		if !interrupt() {
			c.disconnect()
		}
	}()
	err = writeFrame(conn, maxRequest, request{Instance: c.instance, Method: method, Params: params})
	var reply response
	if err == nil {
		err = readFrame(conn, maxResponse, &reply)
	}
	if err != nil {
		c.disconnect()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c.instance = ""
		return desktopRestarted()
	}
	if reply.Error != nil {
		return reply.Error
	}
	return json.Unmarshal(reply.Data, output)
}
