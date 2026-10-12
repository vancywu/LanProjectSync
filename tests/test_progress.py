import tempfile
import threading
import time
import unittest
from pathlib import Path
from lansync.network import Service, Client
from lansync.progress import ProgressRelay
from lansync.core import SyncError,scan,build_plan,prepare_backups

class ProgressTests(unittest.TestCase):
    def test_progress_relay_carries_transfer_and_reads_receiver_preparation(self):
        with tempfile.TemporaryDirectory() as temp:
            root=Path(temp); notices=[]; received=[]
            cfg=lambda ident:{'id':ident,'name':ident,'code':'paired-test-code','projects':{}}
            a=Service(root/'a',cfg('a'),port=0,discovery=False)
            b=Service(root/'b',cfg('b'),port=0,discovery=False,notify=lambda k,v:notices.append((k,v)))
            try:
                client=Client('127.0.0.1',b.port,'paired-test-code');client.info()
                with ProgressRelay(client,a,received.append) as relay:
                    relay.publish('transfer',50,100,'file.bin',20)
                    b.stage('backup',2,4,'old.bin')
                    deadline=time.monotonic()+4
                    while time.monotonic()<deadline and (not received or not any(k=='peer-progress' and v['done']==50 for k,v in notices)):time.sleep(.02)
                    self.assertEqual(received[-1]['phase'],'backup')
                    self.assertTrue(any(k=='peer-progress' and v['done']==50 and v['total']==100 for k,v in notices))
                self.assertEqual(notices[-1][1]['phase'],'idle')
                self.assertFalse(a.jobs);self.assertFalse(b.jobs)
            finally:a.close();b.close()
    def test_old_peer_never_gets_extra_requests(self):
        from types import SimpleNamespace
        with ProgressRelay(SimpleNamespace(phase_progress=False),None,lambda _:None) as relay:
            relay.publish('transfer',5,10)
            self.assertIsNone(relay.thread)
    def test_progress_validation_and_backup_counts(self):
        from types import SimpleNamespace
        receiver=SimpleNamespace(notify=lambda *args:None)
        with self.assertRaises(SyncError):Service.accept_progress(receiver,{'phase':'apply','task_id':'../bad','done':0,'total':1})
        with tempfile.TemporaryDirectory() as temp:
            root=Path(temp);a=root/'a';b=root/'b';a.mkdir();b.mkdir()
            (a/'one.txt').write_text('new');(b/'one.txt').write_text('old');events=[]
            plan=build_plan(scan(a),scan(b),[''])
            prepare_backups(b,plan,root/'backup',scan_progress=lambda *v:events.append(v))
            self.assertIn(('backup',1,1,'one.txt'),events)
