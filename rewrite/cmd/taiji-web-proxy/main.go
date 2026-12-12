package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"time"

	"lanprojectsync/internal/taijiweb"
)

func main() {
	model := flag.String("web-model", "", "网页版模型 ID，默认使用网页当前默认模型")
	agree := flag.Bool("agree", false, "已同意太极AI 网页用户协议和隐私政策")
	flag.Parse()
	if err := run(*model, *agree); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(model string, agree bool) error {
	if !agree {
		return errors.New("请先阅读并同意太极AI 网页的用户协议与隐私政策，再使用 -agree")
	}
	var credentials struct {
		Account  string `json:"account"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&credentials); err != nil ||
		credentials.Account == "" || credentials.Password == "" {
		return errors.New("请从标准输入传入包含 account 和 password 的 JSON")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	loginCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	client, err := taijiweb.SignIn(loginCtx, credentials.Account, credentials.Password)
	if err != nil {
		return err
	}
	if model == "" {
		model, err = client.DefaultModel(loginCtx)
		if err != nil {
			return err
		}
	}
	cancel()

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	key := rand.Text()
	server := &http.Server{
		Handler: taijiweb.Gateway(client, model, key), ReadHeaderTimeout: 5 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	context.AfterFunc(ctx, func() { _ = server.Close() })
	fmt.Printf("Local Base URL: http://%s/v1\nLocal API key: %s\nModel ID: %s\n", listener.Addr(), key, taijiweb.LocalModel)
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
