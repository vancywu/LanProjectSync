package main

import (
	"testing"

	"lanprojectsync/internal/engine"
)

func TestResumePeerMatches(t *testing.T) {
	client := &engine.Client{Address: "192.0.2.10:47821", Info: engine.Info{ID: "peer-a"}}
	cases := []struct {
		name   string
		resume TransferResume
		want   bool
	}{
		{name: "current peer id", resume: TransferResume{PeerID: "peer-a"}, want: true},
		{name: "different peer id", resume: TransferResume{PeerID: "peer-b", PeerAddress: "192.0.2.10:47821"}, want: false},
		{name: "legacy matching address", resume: TransferResume{PeerAddress: "192.0.2.10:47821"}, want: true},
		{name: "legacy different address", resume: TransferResume{PeerAddress: "192.0.2.11:47821"}, want: false},
		{name: "unknown legacy peer", resume: TransferResume{}, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resumePeerMatches(client, tc.resume); got != tc.want {
				t.Fatalf("resumePeerMatches() = %v, want %v", got, tc.want)
			}
		})
	}
	if resumePeerMatches(nil, TransferResume{}) {
		t.Fatal("nil client must not match")
	}
}
