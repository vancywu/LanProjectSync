import http.client
import json
import tempfile
import threading
import time
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch
from lansync.web import BrowserClient, BrowserServer
from lansync.network import Service
from lansync.core import scan, build_plan

class WebClientTests(unittest.TestCase):
    def setUp(self):
        self.temp=tempfile.TemporaryDirectory(); self.root=Path(self.temp.name)
        self.args=SimpleNamespace(name='Web test',port=0,no_discovery=True)
        self.pick=None
        self.model=BrowserClient(self.root/'app',self.args,lambda kind:self.pick)
        self.server=BrowserServer(self.model)
        self.thread=threading.Thread(target=self.server.serve_forever,daemon=True);self.thread.start()
        self.peer_root=self.root/'peer-project'; self.peer_root.mkdir()
        self.remote=Service(self.root/'peer-data',{'id':'peer','name':'Peer','code':self.model.config['code'],
            'parallel_files':16,'projects':{'remote':{'name':'Project','path':str(self.peer_root),'excludes':[]}}},port=0,discovery=False)
    def tearDown(self):
        self.model.cancel.set()
        deadline=time.monotonic()+5
        while self.model.busy and time.monotonic()<deadline: time.sleep(.02)
        self.server.shutdown();self.server.server_close();self.model.close();self.remote.close();self.temp.cleanup()
    def request(self,path,action=None,headers=None,token=True):
        connection=http.client.HTTPConnection('127.0.0.1',self.server.server_port,timeout=10)
        head={'Content-Type':'application/json'}
        if token:head['X-LPS-Token']=self.server.token
        if headers:head.update(headers)
        connection.request('POST' if action else 'GET',path,json.dumps(action) if action else None,head)
        response=connection.getresponse();body=response.read();status=response.status;connection.close()
        return status,body
    def wait(self):
        deadline=time.monotonic()+10
        while self.model.busy and time.monotonic()<deadline:time.sleep(.02)
        self.assertFalse(self.model.busy);self.assertFalse(self.model.error,self.model.error)
    def connect(self):self.model.connect(f'127.0.0.1:{self.remote.port}')
    def test_local_assets_and_authenticated_state(self):
        status,body=self.request('/');self.assertEqual(status,200);self.assertIn('邻同步',body.decode())
        for path in ('/app.js','/style.css','/icons/send.svg'):
            self.assertEqual(self.request(path)[0],200)
        self.assertEqual(self.request('/api/state',token=False)[0],403)
        self.assertEqual(json.loads(self.request('/api/state')[1])['name'],'Web test')
    def test_origin_host_and_path_traversal_are_rejected(self):
        self.assertEqual(self.request('/api/state',headers={'Host':'evil.example'})[0],403)
        for _ in range(10):
            self.assertEqual(self.request('/api/action',{'action':'add-project'},headers={'Origin':'https://evil.example'})[0],403)
        self.assertEqual(self.request('/icons/../../settings.json')[0],404)
    def test_project_add_uses_path_identity(self):
        first=self.root/'one'/'Project';second=self.root/'two'/'Project';first.mkdir(parents=True);second.mkdir(parents=True)
        for path in (first,second):
            self.pick=str(path);self.model.command('add-project',{});self.wait()
        self.assertEqual(len(self.model.config['projects']),2)
        self.pick=str(first);self.model.command('add-project',{});time.sleep(.1)
        self.assertEqual(len(self.model.config['projects']),2)
    def test_project_preview_uses_cached_scan_for_selected_paths(self):
        local=self.root/'local';local.mkdir();(local/'a.txt').write_text('new');(local/'b.txt').write_text('other')
        self.model.config['projects']['local']={'name':'Project','path':str(local),'excludes':[]}
        self.connect();value={'project':'local','remote':'remote','kind':'project'}
        self.model.prepare(value);self.assertEqual(self.model.preview_info()['summary']['copy'],2)
        with patch('lansync.web.scan',side_effect=AssertionError('must not rescan')):
            self.model.prepare(dict(value,selections=['a.txt'],reuse_scan=True))
        self.assertEqual(self.model.preview_info()['summary']['copy'],1)
    def test_standalone_send_approval_and_transfer(self):
        folder=self.root/'Bundle';folder.mkdir();(folder/'item.txt').write_text('payload');(folder/'empty').mkdir()
        self.pick=str(folder);self.connect();self.model.prepare({'kind':'directory'})
        preview=self.model.preview_info();self.model.command('send',{'id':preview['id']})
        deadline=time.monotonic()+5
        while not self.remote.jobs and time.monotonic()<deadline:time.sleep(.02)
        self.assertTrue(self.remote.jobs)
        job=next(iter(self.remote.jobs.values()));self.assertEqual(job['state'],'waiting')
        self.assertFalse((self.peer_root/'Bundle').exists())
        self.remote.approve(job['id'],str(self.peer_root));self.wait()
        self.assertEqual((self.peer_root/'Bundle'/'item.txt').read_text(),'payload')
        self.assertTrue((self.peer_root/'Bundle'/'empty').is_dir())
    def test_selected_pull_preserves_other_files_and_requires_approval(self):
        local=self.root/'local';local.mkdir();(local/'keep.txt').write_text('keep')
        (self.peer_root/'result.txt').write_text('remote result')
        self.model.config['projects']['local']={'name':'Project','path':str(local),'excludes':[]}
        self.connect();self.model.prepare({'project':'local','remote':'remote','direction':'pull','selections':['result.txt']})
        self.model.command('send',{'id':self.model.preview['id']})
        deadline=time.monotonic()+5
        while not self.remote.jobs and time.monotonic()<deadline:time.sleep(.02)
        job=next(iter(self.remote.jobs.values()));self.assertFalse((local/'result.txt').exists())
        self.remote.approve(job['id']);self.wait()
        self.assertEqual((local/'result.txt').read_text(),'remote result');self.assertEqual((local/'keep.txt').read_text(),'keep')
    def test_disconnect_reconnect_and_disabled_preview(self):
        self.connect();old_session=self.model.session;self.model.disconnect();self.assertIsNone(self.model.peer)
        self.connect();self.assertNotEqual(old_session,self.model.session)
        self.assertTrue(self.model.snapshot()['peer'])
        with self.assertRaisesRegex(Exception,'预览已失效'):self.model.send('old-preview')
    def test_invalid_backup_project_cannot_clear_all_backups(self):
        backup=self.model.data/'backups'/'saved';backup.mkdir(parents=True);(backup/'keep').write_text('keep')
        with self.assertRaisesRegex(Exception,'项目已移除'):self.model.command('clear-backups',{'project':'gone'})
        self.assertTrue((backup/'keep').exists())

if __name__=='__main__':unittest.main()
