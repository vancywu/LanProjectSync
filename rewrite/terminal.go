package main

import (
	"context"
	"errors"
	"time"

	"lanprojectsync/internal/terminal"
)

func (a *App) initTerminals() error {
	manager, err := terminal.New(a.data, a.changed)
	if err != nil {
		return err
	}
	vault, err := terminal.OpenVault(a.data)
	if err != nil {
		// A copied or damaged DPAPI file must not prevent project sync from starting.
		// Retry and report the error only when this user requests outgoing terminal access.
		vault = nil
	}
	a.mu.Lock()
	a.terminals = manager
	a.terminalVault = vault
	a.service.SetTerminal(manager)
	a.mu.Unlock()
	return nil
}

// Terminal is a local UI binding. No LAN route exposes approval or revocation.
func (a *App) Terminal(cmd terminal.Command) (terminal.Reply, error) {
	a.mu.Lock()
	manager := a.terminals
	a.mu.Unlock()
	switch cmd.Op {
	case "approve", "reject":
		return terminal.Reply{}, manager.Decide(cmd.ID, cmd.Op == "approve")
	case "revoke":
		return terminal.Reply{}, manager.Revoke(cmd.ID)
	case "end-local":
		return terminal.Reply{}, manager.EndLocal(cmd.ID)
	}
	a.mu.Lock()
	client := a.client
	peer := a.peer
	name := a.cfg.Name
	device := a.cfg.ID
	vault := a.terminalVault
	task := a.task
	a.mu.Unlock()
	if client == nil || peer == nil {
		return terminal.Reply{}, errors.New("请先连接设备")
	}
	if vault == nil {
		var err error
		vault, err = terminal.OpenVault(a.data)
		if err != nil {
			return terminal.Reply{}, err
		}
	}
	if !peer.Capabilities["remote_terminal"] {
		return terminal.Reply{}, errors.New("对端需要支持远程终端的 Windows 新版")
	}
	pin := client.Pin()
	if pin == "" {
		return terminal.Reply{}, errors.New("设备身份尚未确认，请重新连接")
	}
	secret, err := vault.Get(pin)
	if err != nil {
		return terminal.Reply{}, err
	}
	cmd.Secret = secret
	cmd.Name = nameIfRequest(cmd, name)
	cmd.Device = device
	// Independent contexts ensure sync cancellation never kills a terminal session.
	ctx, cancel := context.WithTimeout(task, 20*time.Second)
	defer cancel()
	var reply terminal.Reply
	a.terminalConnMu.Lock()
	if a.terminalConnection == nil || a.terminalConnection.Address != client.Address || a.terminalConnection.Pin() != pin {
		if a.terminalConnection != nil {
			a.terminalConnection.Close()
		}
		a.terminalConnection = client.ControlClient()
	}
	connection := a.terminalConnection
	a.terminalConnMu.Unlock()
	err = connection.Call(ctx, "POST", "/terminal", cmd, &reply, "")
	return reply, err
}
func (a *App) closeTerminalConnection() {
	a.terminalConnMu.Lock()
	defer a.terminalConnMu.Unlock()
	if a.terminalConnection != nil {
		a.terminalConnection.Close()
		a.terminalConnection = nil
	}
}
func nameIfRequest(cmd terminal.Command, name string) string {
	if cmd.Op == "request" {
		return name
	}
	return cmd.Name
}
