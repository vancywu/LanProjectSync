package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestPythonProtocolInteroperability(t *testing.T) {
	python := os.Getenv("LPS_TEST_PYTHON")
	if python == "" {
		t.Skip("optional legacy interpreter")
	}
	repo, _ := filepath.Abs("../../..")
	base := t.TempDir()
	src := filepath.Join(base, "source")
	dst := filepath.Join(base, "target")
	os.MkdirAll(src, 0700)
	os.MkdirAll(dst, 0700)
	put(t, src, "中文/one.txt", "Go to Python")
	put(t, src, "two.txt", "batch")
	helper := filepath.Join(base, "legacy.py")
	script := `import sys,json,time,threading
from pathlib import Path
sys.path.insert(0,sys.argv[1])
from lansync.network import Service
base=Path(sys.argv[2]);data=base/'python-data';data.mkdir()
s=Service(data,{'id':'legacy-test','name':'Legacy','code':'mixed-test-pairing-code','projects':{'p':{'name':'P','path':str(base/'target'),'excludes':[]}},'parallel_files':16},port=0,discovery=False)
def approve():
 while not s.stop.is_set():
  with s.lock: ids=[i for i,j in s.jobs.items() if j['state']=='waiting']
  for i in ids:
   try: s.approve(i,str(base/'target'))
   except Exception as e: print(str(e),file=sys.stderr)
  time.sleep(.02)
threading.Thread(target=approve,daemon=True).start()
print(json.dumps({'port':s.port}),flush=True)
sys.stdin.readline();s.close()
`
	os.WriteFile(helper, []byte(script), 0600)
	ctx, cn := context.WithTimeout(context.Background(), 60*time.Second)
	defer cn()
	cmd := exec.CommandContext(ctx, python, helper, repo, base)
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	var errors bytes.Buffer
	cmd.Stderr = &errors
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { stdin.Write([]byte("quit\n")); cmd.Wait() }()
	line, err := bufio.NewReader(stdout).ReadBytes('\n')
	if err != nil {
		t.Fatalf("%v %s", err, errors.String())
	}
	var ready struct{ Port int }
	json.Unmarshal(line, &ready)
	c := NewClient(fmt.Sprintf("127.0.0.1:%d", ready.Port), "mixed-test-pairing-code")
	defer c.Close()
	if _, err = c.Connect(ctx, nil); err != nil {
		t.Fatal(err)
	}
	p := plan(t, src, dst, []string{""}, false)
	req := Request{Project: "p", Direction: "push", Plan: p, Requester: "Go", RequestID: ID()}
	var reply struct {
		ID string `json:"id"`
	}
	if err = c.Call(ctx, "POST", "/jobs", req, &reply, ""); err != nil {
		t.Fatal(err)
	}
	wait := func(id string) Status {
		for i := 0; i < 200; i++ {
			var st Status
			err = c.Call(ctx, "GET", "/jobs/"+id, nil, &st, "")
			if err != nil {
				t.Fatal(err)
			}
			if st.State == "approved" {
				return st
			}
			if Terminal(st.State) {
				t.Fatalf("%+v %s", st, errors.String())
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatal("approval timeout")
		return Status{}
	}
	pushedID := reply.ID
	st := wait(reply.ID)
	if _, err = Transfer(ctx, c, reply.ID, src, filepath.Join(base, "go-data"), p, "push", st.Grant, nil, 16, nil, nil); err != nil {
		t.Fatalf("Go push: %v %s", err, errors.String())
	}
	body, _ := os.ReadFile(filepath.Join(dst, "中文", "one.txt"))
	if string(body) != "Go to Python" {
		t.Fatal("wrong payload")
	}
	pull := filepath.Join(base, "pull")
	os.MkdirAll(pull, 0700)
	p = plan(t, dst, pull, []string{""}, false)
	req = Request{Project: "p", Direction: "pull", Plan: p, Requester: "Go", RequestID: ID()}
	if err = c.Call(ctx, "POST", "/jobs", req, &reply, ""); err != nil {
		t.Fatal(err)
	}
	st = wait(reply.ID)
	if _, err = Transfer(ctx, c, reply.ID, pull, filepath.Join(base, "pull-data"), p, "pull", st.Grant, nil, 16, nil, nil); err != nil {
		t.Fatalf("Go pull: %v", err)
	}
	if _, err = Restore(ctx, filepath.Join(base, "python-data", "backups", pushedID, "journal.json"), false, nil); err != nil {
		t.Fatalf("Legacy project backup restore: %v", err)
	}
	if _, err = os.Stat(filepath.Join(dst, "two.txt")); !os.IsNotExist(err) {
		t.Fatal("legacy project restore retained new files")
	}
	// Fast standalone batching also preserves legacy backup compatibility.
	bundle := filepath.Join(src, "Bundle")
	os.MkdirAll(bundle, 0700)
	for i := 0; i < 300; i++ {
		put(t, bundle, fmt.Sprintf("tiny-%03d.txt", i), "fast")
	}
	meta, _, err := Scan(ctx, bundle, nil, true, 16, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	source := Manifest{"Bundle": {Kind: "dir"}}
	for name, entry := range meta {
		source["Bundle/"+name] = entry
	}
	fastPlan, err := BuildPlan(source, Manifest{}, []string{"Bundle"}, false)
	if err != nil {
		t.Fatal(err)
	}
	fastReq := Request{Kind: "single-directory", Directory: "Bundle", Direction: "push", Plan: fastPlan, Requester: "Go", RequestID: ID(), Fast: true}
	if err = c.Call(ctx, "POST", "/jobs", fastReq, &reply, ""); err != nil {
		t.Fatal(err)
	}
	st = wait(reply.ID)
	if _, err = Transfer(ctx, c, reply.ID, src, filepath.Join(base, "fast-data"), fastPlan, "push", st.Grant, nil, 16, nil, nil); err != nil {
		t.Fatalf("Fast legacy send: %v", err)
	}
	record := filepath.Join(base, "python-data", "backups", reply.ID, "journal.json")
	if _, err = Restore(ctx, record, false, nil); err != nil {
		t.Fatalf("Legacy bulk backup restore: %v", err)
	}
	if _, err = os.Stat(filepath.Join(dst, "Bundle")); !os.IsNotExist(err) {
		t.Fatal("legacy bulk restore retained new folder")
	}
	// A legacy Python requester uploads into the new Go receiver.
	_, godst, _, s, _ := fixture(t)
	helper2 := filepath.Join(base, "requester.py")
	script2 := `import sys
from pathlib import Path
sys.path.insert(0,sys.argv[1])
from lansync.network import Client,transfer
from lansync.core import scan,build_plan
c=Client('127.0.0.1',int(sys.argv[2]),'paired-integration-code');c.info()
root=Path(sys.argv[3]);data=Path(sys.argv[4]);data.mkdir()
p=build_plan(scan(root),{},[''],False)
j=c.call('POST','/jobs',obj={'project':'project','direction':'push','plan':p,'requester':'Python'})['id']
import time
while True:
 st=c.call('GET','/jobs/'+j)
 if st['state']=='approved':break
 if st['state'] in ('failed','rejected'):raise Exception(st)
 time.sleep(.02)
transfer(c,j,p,'push',root,data,st['grant'],parallel_files=16)
`
	os.WriteFile(helper2, []byte(script2), 0600)
	approved := make(chan struct{})
	go func() {
		defer close(approved)
		for ctx.Err() == nil {
			s.Mu.Lock()
			id := ""
			for k, j := range s.Jobs {
				if j.State == "waiting" {
					id = k
					break
				}
			}
			s.Mu.Unlock()
			if id != "" {
				s.Approve(id, "")
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	output, err := exec.CommandContext(ctx, python, helper2, repo, fmt.Sprint(s.Port()), src, filepath.Join(base, "requester-data")).CombinedOutput()
	if err != nil {
		t.Fatalf("Python push: %v %s", err, output)
	}
	<-approved
	body, _ = os.ReadFile(filepath.Join(godst, "two.txt"))
	if string(body) != "batch" {
		t.Fatal("legacy upload failed")
	}
}
