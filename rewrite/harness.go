package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"

	"lanprojectsync/internal/agentapi"
	"lanprojectsync/internal/app"
	"lanprojectsync/internal/mcpserver"
)

func runHarness(args []string) (bool, error) {
	if len(args) == 0 || (args[0] != "--mcp" && args[0] != "ctl") {
		return false, nil
	}
	flags := flag.NewFlagSet("GeneralStore "+args[0], flag.ContinueOnError)
	data := flags.String("data", "", "桌面端的数据目录（绝对路径）")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：GeneralStore --mcp [--data <绝对路径>]")
		fmt.Fprintln(flags.Output(), "      GeneralStore ctl [--data <绝对路径>] peers [--cursor <游标>]")
		fmt.Fprintln(flags.Output(), "      GeneralStore ctl [--data <绝对路径>] projects [--peer <设备 ID>] [--cursor <游标>]")
		fmt.Fprintln(flags.Output(), "      GeneralStore ctl [--data <绝对路径>] sync --peer <设备 ID> --local <项目 ID> --remote <项目 ID> [--direction push|pull] [--mirror]")
		fmt.Fprintln(flags.Output(), "      GeneralStore ctl [--data <绝对路径>] send --peer <设备 ID> --local <项目 ID> --path <项目相对路径>")
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return true, nil
		}
		return true, err
	}
	if *data == "" {
		var err error
		*data, err = app.DefaultDataDir()
		if err != nil {
			return true, err
		}
	}
	if !filepath.IsAbs(*data) {
		return true, fmt.Errorf("--data 需要绝对路径")
	}
	client := agentapi.NewClient(filepath.Clean(*data))
	defer client.Close()
	if args[0] == "--mcp" {
		if flags.NArg() != 0 {
			return true, fmt.Errorf("--mcp 仅接受 --data")
		}
		return true, mcpserver.Serve(context.Background(), appVersion, client)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return true, runControl(ctx, client, flags.Args())
}

func runControl(ctx context.Context, client *agentapi.Client, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("请选择 ctl peers、projects、sync 或 send")
	}
	if args[0] == "sync" || args[0] == "send" {
		return runTransferControl(ctx, client, args, os.Stdout)
	}
	flags := flag.NewFlagSet("GeneralStore ctl "+args[0], flag.ContinueOnError)
	var peerID string
	if args[0] == "projects" {
		flags.StringVar(&peerID, "peer", "", "已配对设备 ID")
	}
	cursor := flags.Int("cursor", 0, "上一页返回的游标")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("存在多余的 ctl 参数")
	}
	var method string
	var input, output any
	switch args[0] {
	case "peers":
		method, input, output = agentapi.ListPeers, agentapi.PeersInput{Cursor: *cursor}, new(agentapi.PeersOutput)
	case "projects":
		method, input, output = agentapi.ListProjects, agentapi.ProjectsInput{PeerID: peerID, Cursor: *cursor}, new(agentapi.ProjectsOutput)
	default:
		return fmt.Errorf("未知控制命令 %q", args[0])
	}
	if err := client.Call(ctx, method, input, output); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(output)
}
