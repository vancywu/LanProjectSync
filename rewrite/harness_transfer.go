package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"lanprojectsync/internal/agentapi"
	"lanprojectsync/internal/engine"
)

func runTransferControl(ctx context.Context, client *agentapi.Client, args []string, output io.Writer) error {
	flags := flag.NewFlagSet("GeneralStore ctl "+args[0], flag.ContinueOnError)
	peer := flags.String("peer", "", "已配对设备 ID")
	local := flags.String("local", "", "本机项目 ID")
	sync := args[0] == "sync"
	var preview agentapi.SyncPreviewInput
	var send agentapi.SendInput
	if sync {
		flags.StringVar(&preview.RemoteProjectID, "remote", "", "对端项目 ID")
		flags.StringVar(&preview.Direction, "direction", "push", "同步方向 push 或 pull")
		flags.BoolVar(&preview.Mirror, "mirror", false, "生成镜像计划")
		flags.Func("select", "相对项目路径，可重复指定", func(path string) error {
			preview.Selections = append(preview.Selections, path)
			return nil
		})
		flags.Func("exclude", "本次排除的相对项目路径，可重复指定", func(path string) error {
			preview.Exclusions = append(preview.Exclusions, path)
			return nil
		})
	} else {
		flags.StringVar(&send.Path, "path", "", "项目内文件或目录的相对路径")
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *peer == "" || *local == "" || sync && preview.RemoteProjectID == "" || !sync && send.Path == "" {
		return fmt.Errorf("参数缺失或无效，请使用 ctl %s --help 查看用法", args[0])
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	encoder := json.NewEncoder(output)
	var job agentapi.JobOutput
	// IPC calls have their own deadlines. Keep the socket open across Ctrl+C
	// so the same session can cancel a job it has already submitted.
	callCtx := context.WithoutCancel(ctx)
	if sync {
		preview.PeerID, preview.LocalProjectID = *peer, *local
		var accepted agentapi.JobAccepted
		if err := client.Call(callCtx, agentapi.SyncPreview, preview, &accepted); err != nil {
			return err
		}
		state, err := followControlJob(ctx, client, encoder, agentapi.JobOutput{JobID: accepted.JobID, State: agentapi.JobPreparing})
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if state.Preview == nil {
			return &agentapi.Error{Code: "PREVIEW_EXPIRED", Message: "预览已过期，请重新检查"}
		}
		input := agentapi.SyncExecuteInput{PreviewID: state.Preview.PreviewID, RequestID: engine.ID()}
		if err := client.Call(callCtx, agentapi.SyncExecute, input, &job); err != nil {
			return err
		}
	} else {
		send.PeerID, send.LocalProjectID, send.RequestID = *peer, *local, engine.ID()
		if err := client.Call(callCtx, agentapi.Send, send, &job); err != nil {
			return err
		}
	}
	_, err := followControlJob(ctx, client, encoder, job)
	return err
}

func followControlJob(ctx context.Context, client *agentapi.Client, output *json.Encoder, initial agentapi.JobOutput) (agentapi.JobOutput, error) {
	if err := output.Encode(initial); err != nil {
		return initial, err
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	callCtx := context.WithoutCancel(ctx)
	interrupt := ctx.Done()
	input := agentapi.JobInput{JobID: initial.JobID}
	last := initial
	for {
		var job agentapi.JobOutput
		method := agentapi.JobStatus
		if interrupt != nil && ctx.Err() != nil {
			var stop context.CancelFunc
			callCtx, stop = context.WithTimeout(callCtx, 25*time.Second)
			defer stop()
			interrupt, method = nil, agentapi.JobCancel
		}
		if err := client.Call(callCtx, method, input, &job); err != nil {
			return last, err
		}
		if last.State != job.State || last.Phase != job.Phase || last.Done != job.Done || last.Total != job.Total || job.Error != nil {
			if err := output.Encode(job); err != nil {
				return job, err
			}
		}
		last = job
		for result := job.Result; result != nil && result.NextCursor > input.Cursor; {
			input.Cursor = result.NextCursor
			var page agentapi.JobOutput
			if err := client.Call(callCtx, agentapi.JobStatus, input, &page); err != nil {
				return last, err
			}
			if err := output.Encode(page); err != nil {
				return last, err
			}
			result = page.Result
		}
		if last.Error != nil {
			return last, last.Error
		}
		switch last.State {
		case agentapi.JobCompleted, agentapi.JobPartial:
			return last, nil
		case agentapi.JobCancelled, agentapi.JobRejected, agentapi.JobExpired, agentapi.JobInterrupted, agentapi.JobFailed:
			return last, fmt.Errorf("任务 %s 结束，状态 %s", last.JobID, last.State)
		}
		select {
		case <-ticker.C:
		case <-interrupt:
		case <-callCtx.Done():
			return last, callCtx.Err()
		}
	}
}
