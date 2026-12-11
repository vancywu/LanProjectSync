package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"testing"

	"lanprojectsync/internal/agentapi"
)

func TestHarnessCLITransferKeepsSessionAndPages(t *testing.T) {
	for _, args := range [][]string{
		{"sync", "--peer", "peer", "--local", "local", "--remote", "remote", "--direction", "pull", "--mirror", "--select", "src", "--exclude", "src/cache"},
		{"send", "--peer", "peer", "--local", "local", "--path", "reports/summary.txt"},
	} {
		t.Run(args[0], func(t *testing.T) {
			var owner *agentapi.Session
			var calls []string
			data := t.TempDir()
			server, err := agentapi.Listen(data, func(_ context.Context, session *agentapi.Session, method string, raw json.RawMessage) (any, error) {
				if owner != nil && owner != session {
					return nil, fmt.Errorf("IPC session changed during transfer")
				}
				owner = session
				calls = append(calls, method)
				switch method {
				case agentapi.SyncPreview:
					var input agentapi.SyncPreviewInput
					if json.Unmarshal(raw, &input) != nil || input.PeerID != "peer" || input.LocalProjectID != "local" || input.RemoteProjectID != "remote" || input.Direction != "pull" || !input.Mirror || !slices.Equal(input.Selections, []string{"src"}) || !slices.Equal(input.Exclusions, []string{"src/cache"}) {
						return nil, fmt.Errorf("incorrect preview input: %s", raw)
					}
					return agentapi.JobAccepted{JobID: "scan"}, nil
				case agentapi.SyncExecute:
					var input agentapi.SyncExecuteInput
					if json.Unmarshal(raw, &input) != nil || input.PreviewID != "preview" || len(input.RequestID) != 32 {
						return nil, fmt.Errorf("incorrect execute input: %s", raw)
					}
					return agentapi.JobOutput{JobID: "transfer", State: agentapi.JobLocalConfirm, RequestID: input.RequestID}, nil
				case agentapi.Send:
					var input agentapi.SendInput
					if json.Unmarshal(raw, &input) != nil || input.PeerID != "peer" || input.LocalProjectID != "local" || input.Path != "reports/summary.txt" || len(input.RequestID) != 32 {
						return nil, fmt.Errorf("incorrect send input: %s", raw)
					}
					return agentapi.JobOutput{JobID: "transfer", State: agentapi.JobPreparing, RequestID: input.RequestID}, nil
				case agentapi.JobStatus:
					var input agentapi.JobInput
					if err := json.Unmarshal(raw, &input); err != nil {
						return nil, err
					}
					if input.JobID == "scan" {
						return agentapi.JobOutput{JobID: "scan", State: agentapi.JobCompleted, Preview: &agentapi.SyncPreviewResult{PreviewID: "preview"}}, nil
					}
					if input.JobID != "transfer" || input.Cursor > 1 {
						return nil, fmt.Errorf("unexpected query: %+v", input)
					}
					result := &agentapi.JobResult{OK: 1, Skipped: 2}
					if input.Cursor == 0 {
						result.Entries, result.NextCursor = []agentapi.JobResultEntry{{Path: "first", State: "skipped"}}, 1
					} else {
						result.Entries = []agentapi.JobResultEntry{{Path: "second", State: "skipped"}}
					}
					return agentapi.JobOutput{JobID: "transfer", State: agentapi.JobPartial, Result: result}, nil
				}
				return nil, fmt.Errorf("unexpected method %q", method)
			})
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			client := agentapi.NewClient(data)
			defer client.Close()
			var output bytes.Buffer
			if err := runTransferControl(t.Context(), client, args, &output); err != nil {
				t.Fatal(err)
			}
			var pages []agentapi.JobResult
			decoder := json.NewDecoder(&output)
			for {
				var job agentapi.JobOutput
				if err := decoder.Decode(&job); err != nil {
					if err != io.EOF {
						t.Fatal(err)
					}
					break
				}
				if job.Result != nil {
					pages = append(pages, *job.Result)
				}
			}
			if len(pages) != 2 || pages[0].Entries[0].Path != "first" || pages[1].Entries[0].Path != "second" || pages[1].NextCursor != 0 {
				t.Fatalf("result pages = %+v", pages)
			}
			want := []string{agentapi.Send, agentapi.JobStatus, agentapi.JobStatus}
			if args[0] == "sync" {
				want = []string{agentapi.SyncPreview, agentapi.JobStatus, agentapi.SyncExecute, agentapi.JobStatus, agentapi.JobStatus}
			}
			if !slices.Equal(calls, want) {
				t.Fatalf("calls = %v, want %v", calls, want)
			}
		})
	}
}

func TestHarnessCLIInterruptCancelsInSameSession(t *testing.T) {
	ctx, interrupt := context.WithCancel(t.Context())
	defer interrupt()
	var owner *agentapi.Session
	data := t.TempDir()
	server, err := agentapi.Listen(data, func(_ context.Context, session *agentapi.Session, method string, raw json.RawMessage) (any, error) {
		switch method {
		case agentapi.Send:
			owner = session
			interrupt()
			return agentapi.JobOutput{JobID: "send-job", State: agentapi.JobLocalConfirm}, nil
		case agentapi.JobCancel:
			var job agentapi.JobInput
			if json.Unmarshal(raw, &job) != nil || job.JobID != "send-job" || owner != session {
				return nil, fmt.Errorf("cancel did not use the originating job and session")
			}
			return agentapi.JobOutput{JobID: job.JobID, State: agentapi.JobCancelled}, nil
		default:
			return nil, fmt.Errorf("unexpected method %s", method)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client := agentapi.NewClient(data)
	defer client.Close()
	var output bytes.Buffer
	err = runTransferControl(ctx, client, []string{"send", "--peer", "peer", "--local", "local", "--path", "summary.txt"}, &output)
	if err == nil || !bytes.Contains(output.Bytes(), []byte(`"state":"cancelled"`)) {
		t.Fatalf("interrupted send = %s, %v", &output, err)
	}
}
