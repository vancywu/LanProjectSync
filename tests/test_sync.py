import json
import hashlib
import hmac
import gzip
import io
import os
import queue
import tempfile
import threading
import time
import unittest
from types import SimpleNamespace
from unittest.mock import patch
from pathlib import Path
from lansync.core import (scan, scan_file, scan_directory, scan_selected_file, scan_selected_directory,
                          build_plan, apply, restore, SyncError, safe_path,
                          digest_file, equivalent, canonical, ManifestCache, validate_plan, read_journal)
from lansync.network import (Service, Client, transfer, discovery_identity, discovery_packet,
                             connection_active, CONNECTION_TTL, MAX_PARALLEL_FILES,
                             DEFAULT_PARALLEL_FILES, FILE_TRANSFER_TIMEOUT, configured_parallel_files, key_for,
                             register_transfer_stage, cleanup_stale_transfer_stages)
from lansync.storage import clear_data_directory, clear_backups
from lansync.favorites import favorite_identifier, is_favorite
from lansync.project_choices import project_choice_options, project_id_for_choice, project_path_duplicate
from lansync.core import transfer_stage_dir, transfer_stage_path
from lansync.gui import Controller, migrate_config, approved_transfer_plan

class PlanHelperTests(unittest.TestCase):
    def test_approved_transfer_plan_filters_without_mutating_original(self):
        plan={'source':{'a.txt':{'kind':'file'}},'target':{},'selections':[''],
              'actions':[{'op':'copy','path':'a.txt'}, {'op':'copy','path':'b.txt'},
                         {'op':'mkdir','path':'empty'}]}
        filtered=approved_transfer_plan(plan,['a.txt'])
        self.assertEqual([action['path'] for action in filtered['actions']],['a.txt','empty'])
        self.assertEqual([action['path'] for action in plan['actions']],['a.txt','b.txt','empty'])
        self.assertIsNot(filtered,plan)
        self.assertIs(approved_transfer_plan(plan,None),plan)
        skipped=approved_transfer_plan(plan,None,['b.txt'])
        self.assertEqual([action['path'] for action in skipped['actions']],['a.txt','empty'])

    def test_submit_standalone_directory_after_peer_approval(self):
        with tempfile.TemporaryDirectory() as temp:
            base=Path(temp); folder=base/'Bundle'; folder.mkdir()
            (folder/'keep.txt').write_text('keep',encoding='utf-8')
            (folder/'skip.txt').write_text('skip',encoding='utf-8')
            manifest=scan_directory(folder)
            plan=build_plan(manifest,{},['Bundle'])

            class FakeClient:
                def __init__(self): self.request=None
                def call(self,method,path,data=None,**kwargs):
                    if method=='POST':
                        self.request=data
                        self.request_timeout=kwargs.get('timeout')
                        return {'id':'job'}
                    return {'state':'approved','copy_paths':['Bundle/keep.txt'],'grant':'grant'}

            class NeverCancel:
                def is_set(self): return False
                def wait(self,timeout): return False

            controller=Controller.__new__(Controller)
            controller.service=SimpleNamespace(lock=threading.Lock(),project_locks=set())
            controller.cancel_event=NeverCancel()
            controller.config={'id':'sender','name':'Sender','parallel_files':2,'projects':{}}
            controller.data=base/'data'; controller.data.mkdir()
            controller.scan_cache=None; controller.events=queue.Queue(); controller.active_job=None
            results=[]
            controller.work=lambda title,run,completed: results.append(run())
            client=FakeClient()
            with patch('lansync.gui.scan_directory',side_effect=AssertionError('submit must not rescan')) as rescan:
                with patch('lansync.gui.transfer',return_value={'message':'sent'}) as transfer_mock:
                    controller.submit(None,{'name':'Bundle','path':str(base),'excludes':[]},None,
                                      client,plan,'push',source_directory=str(folder))
                rescan.assert_not_called()

            self.assertEqual(len(results),1)
            self.assertEqual(client.request['kind'],'single-directory')
            self.assertEqual(client.request_timeout,1800)
            self.assertEqual(len(client.request['plan']['actions']),len(plan['actions']))
            sent_plan=transfer_mock.call_args.args[2]
            self.assertEqual([action['path'] for action in sent_plan['actions'] if action['op']=='copy'],
                             ['Bundle/keep.txt'])

    def test_submit_project_reuses_reviewed_manifest_without_rescanning(self):
        with tempfile.TemporaryDirectory() as temp:
            base=Path(temp); project=base/'project'; project.mkdir(); data=base/'data'; data.mkdir()
            plan={'source':{'a.txt':{'kind':'file','size':4,'sha256':'a'*64,'mtime_ns':0}},
                  'target':{},'selections':[''],'mirror':False,
                  'actions':[{'op':'copy','path':'a.txt','before':None,
                              'after':{'kind':'file','size':4,'sha256':'a'*64,'mtime_ns':0}}]}

            class FakeClient:
                def __init__(self): self.request=None
                def call(self,method,path,data=None,**kwargs):
                    if method=='POST':
                        self.request=data
                        self.request_timeout=kwargs.get('timeout')
                        return {'id':'job'}
                    return {'state':'approved','grant':'grant'}

            class NeverCancel:
                def is_set(self): return False
                def wait(self,timeout): return False

            controller=Controller.__new__(Controller)
            controller.service=SimpleNamespace(lock=threading.Lock(),project_locks=set(),project=lambda _: {})
            controller.cancel_event=NeverCancel()
            controller.config={'id':'sender','name':'Sender','parallel_files':2,'projects':{}}
            controller.data=data; controller.scan_cache=None; controller.events=queue.Queue(); controller.active_job=None
            controller.work=lambda title,run,completed: run()
            client=FakeClient()
            with patch('lansync.gui.scan',side_effect=AssertionError('submit must not rescan')) as scan_again:
                with patch('lansync.gui.scan_file',side_effect=AssertionError('submit must not rescan')):
                    with patch('lansync.gui.scan_directory',side_effect=AssertionError('submit must not rescan')):
                        with patch('lansync.gui.transfer',return_value={'message':'sent'}):
                            controller.submit('project',{'name':'Project','path':str(project),'excludes':[]},
                                              'remote',client,plan,'push')
                scan_again.assert_not_called()
            self.assertEqual(client.request_timeout,1800)
            self.assertRegex(client.request['request_id'],r'^[0-9a-f]{32}$')
            self.assertEqual(client.request['plan'],plan)

class SyncTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(); self.base = Path(self.temp.name)
        self.a = self.base/'a'; self.b = self.base/'b'; self.data = self.base/'data'
        self.a.mkdir(); self.b.mkdir(); self.data.mkdir()
        self.service = Service(self.data,{'id':'b','name':'测试 B','code':'0123456789abcdef01234567',
                               'projects':{'project':{'name':'项目','path':str(self.b),'excludes':[]}}},port=0,discovery=False)
        self.client = Client('127.0.0.1',self.service.port,'0123456789abcdef01234567')
        info=self.client.info()
        self.assertEqual(info['parallel_files'],DEFAULT_PARALLEL_FILES)
        self.assertTrue(self.client.idempotent_jobs)
    def tearDown(self):
        self.service.close(); self.temp.cleanup()
    def write(self,root,path,text):
        p = root/path; p.parent.mkdir(parents=True,exist_ok=True); p.write_text(text,encoding='utf-8'); return p
    def request(self,direction='push',select=None,mirror=False):
        local,remote = scan(self.a),self.client.manifest('project')
        source,target = (local,remote) if direction=='push' else (remote,local)
        plan = build_plan(source,target,select or [''],mirror)
        r = self.client.call('POST','/jobs',{'project':'project','direction':direction,'plan':plan,'requester':'测试 A'})
        return r['id'],plan

    def fast_directory(self, source, destination):
        manifest=scan_directory(source,metadata_only=True)
        plan=build_plan(manifest,{},[source.name])
        result=self.client.call('POST','/jobs',{'kind':'single-directory','directory_name':source.name,
                                'direction':'push','plan':plan,'fast_send':True})
        jid=result['id']; self.service.approve(jid,str(destination))
        return jid,plan,self.service.status(jid)['grant']

    def test_fast_send_metadata_scan_never_reads_content_or_pollutes_hash_cache(self):
        self.write(self.a,'Bundle/a.txt','abc'); (self.a/'Bundle/empty').mkdir()
        cache=ManifestCache(self.base/'metadata-cache.sqlite')
        reports=[]
        with patch('lansync.core.digest_file',side_effect=AssertionError('no pre-send content hashing')):
            manifest=scan_directory(self.a/'Bundle',metadata_only=True,cache=cache,
                                    progress=lambda *args: reports.append(args))
            single=scan_file(self.a/'Bundle/a.txt',metadata_only=True)
        self.assertIsNone(manifest['Bundle/a.txt']['sha256'])
        self.assertIsNone(single['a.txt']['sha256'])
        self.assertIn('Bundle/empty',manifest)
        self.assertFalse(cache.path.exists())
        self.assertTrue(reports)
        plan=build_plan(manifest,{},['Bundle'])
        validate_plan(plan,allow_deferred=True)
        with self.assertRaises(SyncError): validate_plan(plan)

    def test_fast_directory_batches_mixed_files_and_preserves_backup_restore(self):
        source=self.a/'Bundle'; source.mkdir(); (source/'empty').mkdir()
        for i in range(300): self.write(source,f'small/{i:03}.txt',f'content {i}')
        (source/'large.bin').write_bytes(b'large'*100000)
        self.write(self.b,'Bundle/small/000.txt','old'); self.write(self.b,'Bundle/keep.txt','keep')
        jid,plan,grant=self.fast_directory(source,self.b)
        original=self.service.receive_batch; batches=[]
        def capture(handler,*args):
            batches.append(args[1]); return original(handler,*args)
        with patch.object(self.service,'receive_batch',side_effect=capture):
            result=transfer(self.client,jid,plan,'push',self.a,self.base/'sender-data',grant,parallel_files=2)
        self.assertEqual(result['state'],'complete')
        self.assertGreater(len(batches),1)
        self.assertLessEqual(len(batches),10)
        self.assertEqual((self.b/'Bundle/large.bin').read_bytes(),(source/'large.bin').read_bytes())
        self.assertEqual((self.b/'Bundle/small/299.txt').read_text(),'content 299')
        self.assertTrue((self.b/'Bundle/empty').is_dir())
        self.assertEqual((self.b/'Bundle/keep.txt').read_text(),'keep')
        restore(self.data/'backups'/jid/'journal.json')
        self.assertEqual((self.b/'Bundle/small/000.txt').read_text(),'old')
        self.assertFalse((self.b/'Bundle/large.bin').exists())

    def test_fast_single_file_and_zero_bytes_are_checked_during_upload(self):
        for name,content in [('empty.txt',b''),('large.bin',b'x'*400000)]:
            path=self.a/name; path.write_bytes(content)
            plan=build_plan(scan_file(path,metadata_only=True),{},[name])
            jid=self.client.call('POST','/jobs',{'kind':'single-file','direction':'push','plan':plan,'fast_send':True})['id']
            self.service.approve(jid,str(self.b)); grant=self.service.status(jid)['grant']
            result=transfer(self.client,jid,plan,'push',self.a,self.base/'sender-data',grant)
            self.assertEqual(result['state'],'complete')
            self.assertEqual((self.b/name).read_bytes(),content)

    def test_fast_send_rejects_source_changed_after_preview(self):
        source=self.a/'Bundle'; source.mkdir(); path=self.write(source,'a.txt','abc')
        jid,plan,grant=self.fast_directory(source,self.b)
        path.write_text('changed')
        with self.assertRaises(SyncError): transfer(self.client,jid,plan,'push',self.a,self.base/'sender-data',grant)
        self.assertFalse((self.b/'Bundle').exists())

    def test_deferred_hashes_cannot_be_used_for_project_sync(self):
        self.write(self.a,'a.txt','abc')
        plan=build_plan(scan(self.a,metadata_only=True),{},[''])
        with self.assertRaisesRegex(SyncError,'快速发送请求无效'):
            self.client.call('POST','/jobs',{'kind':'project','project':'project','direction':'push','plan':plan,'fast_send':True})

    def test_batch_rejects_unapproved_duplicate_truncated_and_escaping_paths(self):
        source=self.a/'Bundle'; source.mkdir(); self.write(source,'a.txt','abc')
        jid,plan,grant=self.fast_directory(source,self.b)
        for names,content in [(['../escape'],b'abc'),(['Bundle/a.txt']*2,b'abcabc'),(['Bundle/a.txt'],b'a')]:
            header=canonical(names); payload=len(header).to_bytes(4,'big')+header+content
            with self.assertRaises(SyncError):
                self.client.call('PUT',f'/jobs/{jid}/batch',payload=payload,grant=grant)
        self.assertFalse((self.b/'Bundle').exists())
        self.assertEqual(self.service.jobs[jid]['busy'],0)

    def test_verified_fast_stage_is_not_rehashed_but_tampering_is_rejected(self):
        path=self.write(self.a,'file.txt','abcdef')
        plan=build_plan(scan_file(path,metadata_only=True),{},[path.name])
        jid=self.client.call('POST','/jobs',{'kind':'single-file','direction':'push','plan':plan,'fast_send':True})['id']
        self.service.approve(jid,str(self.b)); grant=self.service.status(jid)['grant']
        self.client.call('PUT',f'/jobs/{jid}/file?path=file.txt',upload=path,expected=plan['source']['file.txt'],grant=grant)
        staged=transfer_stage_path(self.b,'file.txt',jid)
        original=digest_file
        def guard(path,*args):
            if Path(path)==staged: raise AssertionError('verified received file should not be read again')
            return original(path,*args)
        with patch('lansync.core.digest_file',side_effect=guard): self.service.commit(jid,grant)
        self.assertEqual((self.b/'file.txt').read_text(),'abcdef')
        path=self.write(self.a,'another.txt','123456')
        plan=build_plan(scan_file(path,metadata_only=True),{},[path.name])
        jid=self.client.call('POST','/jobs',{'kind':'single-file','direction':'push','plan':plan,'fast_send':True})['id']
        self.service.approve(jid,str(self.b)); grant=self.service.status(jid)['grant']
        self.client.call('PUT',f'/jobs/{jid}/file?path=another.txt',upload=path,expected=plan['source']['another.txt'],grant=grant)
        transfer_stage_path(self.b,'another.txt',jid).write_bytes(b'xxxxxx')
        with self.assertRaisesRegex(SyncError,'暂存文件校验失败'): self.service.commit(jid,grant)
        self.assertFalse((self.b/'another.txt').exists())

    def test_batch_retry_after_lost_acknowledgement_has_exact_progress(self):
        source=self.a/'Bundle'; source.mkdir()
        for i in range(20): self.write(source,f'{i:02}.txt',str(i))
        jid,plan,grant=self.fast_directory(source,self.b)
        original=Client.call; lost=[False]; reports=[]
        def lose_ack(client,method,route,*args,**kwargs):
            result=original(client,method,route,*args,**kwargs)
            if route.endswith('/batch') and not lost[0]:
                lost[0]=True
                raise SyncError('连接中断') from ConnectionResetError('lost reply')
            return result
        with patch.object(Client,'call',new=lose_ack):
            result=transfer(self.client,jid,plan,'push',self.a,self.base/'sender-data',grant,progress=lambda *e:reports.append(e))
        self.assertEqual(result['state'],'complete'); self.assertTrue(lost[0])
        self.assertEqual(sum(p.stat().st_size for p in (self.b/'Bundle').glob('*.txt')),30)
        byte_events=[e for e in reports if len(e)==4]
        self.assertEqual(byte_events[-1][0],30)

    @unittest.skipUnless(os.name=='nt','Windows path prefixes')
    def test_safe_path_accepts_equivalent_windows_extended_prefix(self):
        original=Path.resolve
        def mixed(path,*args,**kwargs):
            resolved=original(path,*args,**kwargs)
            return Path('\\\\?\\'+str(resolved)) if path.name=='result.txt' else resolved
        with patch.object(Path,'resolve',new=mixed):
            self.assertEqual(safe_path(self.a,'result.txt'),self.a/'result.txt')
        with self.assertRaises(SyncError): safe_path(self.a,'../outside.txt')

    def test_fast_new_directory_promotes_once_and_restores(self):
        source=self.a/'Bundle'; source.mkdir();(source/'empty').mkdir()
        for i in range(40): self.write(source,f'{i:02}.txt',str(i))
        jid,plan,grant=self.fast_directory(source,self.b)
        original=os.rename
        with patch('lansync.core.os.rename',wraps=original) as rename:
            result=transfer(self.client,jid,plan,'push',self.a,self.base/'sender-data',grant)
        self.assertEqual(result['state'],'complete'); self.assertEqual(rename.call_count,1)
        journal=read_journal(self.data/'backups'/jid/'journal.json')
        self.assertEqual(journal['bulk_directory'],'Bundle')
        self.assertTrue(equivalent(scan(source),scan(self.b/'Bundle')))
        restore(self.data/'backups'/jid/'journal.json'); self.assertFalse((self.b/'Bundle').exists())

    def test_fast_bulk_crash_before_and_after_rename_is_recoverable(self):
        for after in (False,True):
            source=self.a/('After' if after else 'Before'); source.mkdir();self.write(source,'a.txt','abc')
            jid,plan,grant=self.fast_directory(source,self.b)
            name=source.name+'/a.txt';header=canonical([name]);payload=len(header).to_bytes(4,'big')+header+b'abc'
            self.client.call('PUT',f'/jobs/{jid}/batch',payload=payload,grant=grant)
            original=os.rename
            def interrupted(*args,**kwargs):
                if after: original(*args,**kwargs)
                raise SystemExit('simulated crash')
            with patch('lansync.core.os.rename',side_effect=interrupted):
                with self.assertRaises(SystemExit): self.service.commit(jid,grant)
            self.assertEqual((self.b/source.name).exists(),after)
            restore(self.data/'backups'/jid/'journal.json')
            self.assertFalse((self.b/source.name).exists())
            self.service.cancel(jid)

    def test_fast_bulk_rejects_unrequested_staged_content(self):
        source=self.a/'Bundle';source.mkdir();self.write(source,'a.txt','abc')
        jid,plan,grant=self.fast_directory(source,self.b)
        header=canonical(['Bundle/a.txt']);payload=len(header).to_bytes(4,'big')+header+b'abc'
        self.client.call('PUT',f'/jobs/{jid}/batch',payload=payload,grant=grant)
        transfer_stage_path(self.b,'Bundle/unapproved.txt',jid).write_text('injected')
        with self.assertRaisesRegex(SyncError,'未批准内容'): self.service.commit(jid,grant)
        self.assertFalse((self.b/'Bundle').exists())

    def sync(self,jid,plan,direction='push',cancel=None):
        self.service.approve(jid); status = self.client.call('GET',f'/jobs/{jid}')
        return transfer(self.client,jid,plan,direction,self.a,self.base/'adata',status['grant'],cancel=cancel)
    def test_push_approval_unicode_empty_large_and_gitignored(self):
        self.write(self.a,'结果/忽略.txt','实验输出'); self.write(self.a,'.gitignore','结果/'); (self.a/'空目录').mkdir()
        binary = self.a/'large.bin'; binary.write_bytes(b'0123456789'*350000)
        self.write(self.b,'目标独有.txt','保留')
        self.assertEqual(self.client.info()['id'],'b')
        jid,plan = self.request()
        with self.assertRaises(SyncError):
            self.client.call('PUT',f'/jobs/{jid}/file?path=large.bin',upload=binary,expected=scan(self.a)['large.bin'],grant='invalid')
        self.assertFalse((self.b/'large.bin').exists())
        self.sync(jid,plan)
        self.assertEqual(digest_file(self.b/'large.bin'),digest_file(binary)); self.assertTrue((self.b/'空目录').is_dir())
        self.assertEqual((self.b/'结果/忽略.txt').read_text('utf-8'),'实验输出'); self.assertTrue((self.b/'目标独有.txt').exists())
    def test_pull_partial_multiple_paths_and_restore(self):
        self.write(self.a,'目录/a.txt','旧 A'); self.write(self.a,'b.txt','旧 B'); self.write(self.a,'留.txt','保留')
        self.write(self.b,'目录/a.txt','新 A'); self.write(self.b,'目录/new.txt','新增'); self.write(self.b,'b.txt','新 B'); self.write(self.b,'留.txt','不应拷贝')
        before = scan(self.a); jid,plan = self.request('pull',['目录','b.txt'])
        self.sync(jid,plan,'pull')
        self.assertEqual((self.a/'留.txt').read_text('utf-8'),'保留'); self.assertEqual((self.a/'b.txt').read_text('utf-8'),'新 B')
        restore(self.base/'adata'/'backups'/jid/'journal.json'); self.assertTrue(equivalent(before,scan(self.a)))
    def test_mirror_deletions_and_restore(self):
        self.write(self.a,'共同.txt','新'); self.write(self.b,'共同.txt','旧'); self.write(self.b,'多余/child.txt','独有'); (self.b/'多余/空').mkdir()
        before = scan(self.b); jid,plan = self.request(mirror=True); self.sync(jid,plan)
        self.assertTrue(equivalent(scan(self.a),scan(self.b)))
        restore(self.data/'backups'/jid/'journal.json'); self.assertTrue(equivalent(before,scan(self.b)))
    def test_rejection_wrong_secret_and_path_escape(self):
        self.write(self.a,'a.txt','内容'); jid,plan = self.request(); self.service.cancel(jid,reject=True)
        self.assertEqual(self.client.call('GET',f'/jobs/{jid}')['state'],'rejected')
        with self.assertRaises(SyncError): self.service.approve(jid)
        with self.assertRaises(SyncError): Client('127.0.0.1',self.service.port,'wrong-pairing-secret').info()
        for name in ('../outside','/abs','a/../../b','C:/test','a\\b','CON','x./z'):
            with self.assertRaises(SyncError): safe_path(self.a,name)

    def test_authenticated_info_announces_connecting_device_to_receiver(self):
        notices=[]
        self.service.notify=lambda *event:notices.append(event)
        identity={'id':'device-a','name':'测试 A','port':49123,'announce':True}
        self.assertEqual(self.client.info(identity)['id'],'b')
        with self.service.lock: peer=dict(self.service.discovered['device-a'])
        self.assertEqual((peer['name'],peer['host'],peer['port']),('测试 A','127.0.0.1',49123))
        self.assertTrue(peer['verified'])
        self.assertIn(('peer-connected',{'id':'device-a','name':'测试 A','host':'127.0.0.1','port':49123,'session':None}),notices)
        self.client.info(identity)
        self.assertEqual(sum(event[0]=='peer-connected' for event in notices),1)
        self.client.info({'id':'device-a','name':'测试 A','port':49123,'announce':False})
        self.assertEqual(sum(event[0]=='peer-connected' for event in notices),1)
    def test_connected_peer_lease_and_explicit_disconnect(self):
        session='0123456789abcdef0123456789abcdef'
        identity={'id':'device-a','name':'测试 A','port':49123,'announce':True,'session':session,'connected':True}
        self.client.info(identity)
        with self.service.lock: peer=dict(self.service.discovered['device-a'])
        self.assertTrue(connection_active(peer))
        self.assertFalse(connection_active(peer,peer['connection_seen']+CONNECTION_TTL))
        identity.update(announce=False,connected=False)
        self.client.info(identity)
        with self.service.lock: peer=dict(self.service.discovered['device-a'])
        self.assertFalse(connection_active(peer))
        self.assertIn('connection_ended_at',peer)
    def test_fast_reconnect_notifies_and_old_heartbeat_cannot_revive_session(self):
        notices=[]; self.service.notify=lambda *event:notices.append(event)
        identity={'id':'device-a','name':'Peer','port':49123,'announce':True,'session':'a'*32,'connected':True}
        self.service.remember_peer(identity,'127.0.0.1')
        self.service.remember_peer(dict(identity,announce=False,connected=False),'127.0.0.1')
        newer=dict(identity,session='b'*32)
        self.service.remember_peer(newer,'127.0.0.1')
        self.assertEqual(sum(event[0]=='peer-connected' for event in notices),2)
        self.service.remember_peer(dict(identity,announce=False),'127.0.0.1')
        self.assertEqual(self.service.discovered['device-a']['connection_session'],'b'*32)
        self.service.remember_peer(dict(identity,announce=False,connected=False),'127.0.0.1')
        self.assertTrue(connection_active(self.service.discovered['device-a']))
        self.service.remember_peer(newer,'127.0.0.1')
        self.assertEqual(sum(event[0]=='peer-connected' for event in notices),2)
    def test_remote_manifest_preserves_skipped_paths(self):
        from lansync.core import ScanManifest
        with patch.object(self.service,'scan_project',return_value=ScanManifest({},skipped_names=['NUL'])):
            manifest=self.client.manifest('project')
        self.assertEqual(manifest,{}); self.assertEqual(manifest.skipped_names,['NUL'])
    def test_keep_alive_reuses_one_tls_connection(self):
        before=self.client._connection_count
        with self.client.reuse_connection():
            self.assertEqual(self.client.info()['id'],'b')
            self.assertEqual(self.client.info()['id'],'b')
        self.assertEqual(self.client._connection_count-before,1)
        self.assertIsNone(self.client._session_connection)
    def test_large_remote_manifest_uses_authenticated_gzip_response(self):
        for i in range(100): self.write(self.b,f'group-{i//10}/item-{i:03}.txt',f'content {i}')
        with patch('lansync.network.JSON_LIMIT',4096), patch('lansync.network.gzip.compress',wraps=gzip.compress) as compress:
            manifest=self.client.manifest('project')
        self.assertEqual(sum(entry['kind']=='file' for entry in manifest.values()),100)
        compress.assert_called_once()
    def test_large_manifest_response_rejects_excessive_decompressed_data(self):
        for i in range(30): self.write(self.b,f'item-{i}.txt',str(i))
        with patch('lansync.network.JOB_JSON_LIMIT',4096):
            with self.assertRaisesRegex(SyncError,'响应清单过大'):
                self.client.manifest('project')
    def test_completed_history_keeps_latest_large_job_with_bounded_older_manifests(self):
        class LargeList:
            def __len__(self): return 600_000
        jobs=[{'id':str(i),'plan':{'source':LargeList()},'created':i,'state':'complete'} for i in range(3)]
        self.service.jobs.update({job['id']:job for job in jobs})
        self.service._prune_completed(jobs)
        self.assertNotIn('0',self.service.jobs)
        self.assertNotIn('1',self.service.jobs)
        self.assertIn('2',self.service.jobs)
    def test_directory_job_uses_compact_gzip_beyond_the_legacy_request_limit(self):
        source={'data':{'kind':'dir'}}
        for index in range(400):
            source[f'data/group-{index:04}/result-{index:04}.bin']={
                'kind':'file','size':index,'sha256':hashlib.sha256(str(index).encode()).hexdigest(),'mtime_ns':0}
        plan=build_plan(source,{},['data'])
        request={'kind':'single-directory','directory_name':'data','direction':'push','plan':plan}
        self.assertGreater(len(canonical(request)),4096)
        original=self.service.request; received=[]
        def capture(value):
            received.append(value)
            return original(value)
        with patch('lansync.network.JSON_LIMIT',4096), patch.object(self.service,'request',side_effect=capture):
            result=self.client.call('POST','/jobs',request,timeout=1800)
        self.assertEqual(received[0]['plan_format'],'compact-v1')
        self.assertNotIn('actions',received[0]['plan'])
        self.assertEqual(self.service.jobs[result['id']]['plan'],plan)
        self.assertIn('actions',request['plan'])
    def test_large_job_to_old_peer_fails_before_opening_a_connection(self):
        self.client.compact_jobs=False
        with patch('lansync.network.JSON_LIMIT',32):
            with patch('lansync.network.http.client.HTTPSConnection') as connection:
                with self.assertRaisesRegex(SyncError,'更新两端软件'):
                    self.client.call('POST','/jobs',{'plan':{'padding':'x'*200}})
                connection.assert_not_called()
    def test_large_directory_approval_returns_only_skipped_paths(self):
        source={'data':{'kind':'dir'}}
        for index in range(5000):
            source[f'data/{index}.bin']={'kind':'file','size':0,'sha256':'a'*64,'mtime_ns':0}
        plan=build_plan(source,{},['data'])
        result=self.client.call('POST','/jobs',{'kind':'single-directory','directory_name':'data',
                               'direction':'push','plan':plan})
        with patch('lansync.network.prepare_backups'), patch('lansync.network.register_transfer_stage'):
            self.service.approve(result['id'],str(self.b))
        status=self.client.call('GET',f'/jobs/{result["id"]}')
        self.assertEqual(status['skip_paths'],[])
        self.assertNotIn('copy_paths',status)
        self.assertEqual(len(self.service.jobs[result['id']]['copy_names']),5000)
    def test_empty_target_plan_skips_parent_path_objects_and_accepts_large_manifests(self):
        class LargeManifest(dict):
            def __len__(self): return 1_448_745
        source={'data':{'kind':'dir'},'data/nested/item.bin':{
            'kind':'file','size':1,'sha256':'a'*64,'mtime_ns':0}}
        with patch('lansync.core.PurePosixPath',side_effect=AssertionError('empty target needs no parent walk')):
            plan=build_plan(source,{},[''])
        plan['source']=LargeManifest(plan['source'])
        validate_plan(plan)
    def test_scan_reports_directory_and_file_progress(self):
        for i in range(3): self.write(self.a,f'group/item-{i}.txt',f'value {i}')
        reports=[]
        manifest=scan(self.a,progress=lambda *event:reports.append(event))
        self.assertEqual(len(manifest),4)
        self.assertEqual(reports[0][0],'walk')
        file_reports=[event for event in reports if event[0]=='files']
        self.assertEqual(file_reports[0][1:3],(0,3))
        self.assertEqual(file_reports[-1][1:3],(3,3))
        self.assertEqual(reports[-1][0],'complete')
    def test_peer_without_parallel_capability_falls_back_to_one_worker(self):
        legacy=Client('127.0.0.1',1,'0123456789abcdef01234567')
        legacy.call=lambda *args,**kwargs:{'id':'legacy'}
        legacy.info()
        self.assertEqual(legacy.parallel_files,1)
    def test_peer_transfer_limit_comes_from_settings_and_is_clamped(self):
        self.service.config['parallel_files']=7
        self.assertEqual(self.client.info()['parallel_files'],7)
        self.service.config['parallel_files']=MAX_PARALLEL_FILES+50
        self.assertEqual(self.client.info()['parallel_files'],MAX_PARALLEL_FILES)
        self.assertEqual(configured_parallel_files(0),1)
        self.assertEqual(configured_parallel_files('invalid'),DEFAULT_PARALLEL_FILES)
    def test_scan_hashes_files_in_parallel_and_preserves_manifest(self):
        for i in range(8): self.write(self.a,f'files/{i}.txt',f'content {i}')
        original=digest_file; lock=threading.Lock(); active=[0,0]
        def delayed(path,cancel=None):
            with lock:
                active[0]+=1; active[1]=max(active[1],active[0])
            try:
                time.sleep(.02)
                return original(path,cancel)
            finally:
                with lock: active[0]-=1
        with patch('lansync.core.digest_file',side_effect=delayed):
            manifest=scan(self.a,workers=4)
        self.assertGreater(active[1],1)
        self.assertEqual(len(manifest),9)
        self.assertEqual(manifest['files/3.txt']['sha256'],hashlib.sha256(b'content 3').hexdigest())
    def test_sender_receives_progress_while_peer_applies_changes(self):
        self.write(self.a,'apply/one.txt','new contents')
        job_id,plan=self.request()
        self.service.approve(job_id)
        grant=self.client.call('GET',f'/jobs/{job_id}')['grant']
        progress=[]
        result=transfer(self.client,job_id,plan,'push',self.a,self.base/'sender-data',grant,
                        progress=lambda *event:progress.append(event))
        apply_events=[event for event in progress if len(event)>4 and event[4]=='apply']
        self.assertTrue(apply_events)
        self.assertEqual(apply_events[-1][0:2],(len(plan['actions']),len(plan['actions'])))
        self.assertEqual(result['state'],'complete')
    def test_persistent_manifest_cache_skips_unchanged_hashes_and_rehashes_changed_files(self):
        first=self.write(self.a,'first.txt','abc')
        self.write(self.a,'nested/second.txt','unchanged')
        cache_path=self.data/'scan-cache.sqlite3'
        original=digest_file
        with patch('lansync.core.digest_file',wraps=original) as digest:
            initial=scan(self.a,cache=ManifestCache(cache_path))
            self.assertEqual(digest.call_count,2)
            repeated=scan(self.a,cache=ManifestCache(cache_path))
            self.assertEqual(digest.call_count,2)
            self.assertEqual(initial,repeated)
            before=first.stat()
            first.write_text('xyz',encoding='utf-8')
            os.utime(first,ns=(before.st_atime_ns,before.st_mtime_ns+2_000_000_000))
            changed=scan(self.a,cache=ManifestCache(cache_path))
            self.assertEqual(digest.call_count,3)
        self.assertNotEqual(initial['first.txt']['sha256'],changed['first.txt']['sha256'])
        self.assertEqual(changed['nested/second.txt']['sha256'],initial['nested/second.txt']['sha256'])
    def test_standalone_file_transfer_needs_no_registered_project_and_restores_overwrite(self):
        source=self.write(self.a,'standalone.txt','new contents')
        destination=self.base/'chosen-location'; destination.mkdir()
        old=self.write(destination,'standalone.txt','old contents')
        source_manifest=scan_file(source)
        self.assertEqual(set(source_manifest),{'standalone.txt'})
        self.assertEqual(set(scan_selected_file(destination,'standalone.txt')),{'standalone.txt'})
        self.service.config['projects']={}
        plan=build_plan(source_manifest,{},['standalone.txt'])
        response=self.client.call('POST','/jobs',{'kind':'single-file','direction':'push','plan':plan,
            'filename':'standalone.txt','requester':'测试 A'})
        job_id=response['id']
        self.assertEqual(self.client.call('GET',f'/jobs/{job_id}')['state'],'waiting')
        self.assertFalse(any(p.name=='.lps-transfer-'+job_id for p in destination.iterdir()))
        self.service.approve(job_id,str(destination))
        status=self.client.call('GET',f'/jobs/{job_id}')
        result=transfer(self.client,job_id,plan,'push',source.parent,self.base/'sender-data',status['grant'])
        self.assertEqual(result['state'],'complete')
        self.assertEqual((destination/'standalone.txt').read_text('utf-8'),'new contents')
        restore(self.data/'backups'/job_id/'journal.json')
        self.assertEqual(old.read_text('utf-8'),'old contents')
    def test_standalone_directory_transfer_rechecks_only_selected_target_and_preserves_extras(self):
        source=self.a/'Bundle'; source.mkdir()
        (source/'nested').mkdir(); (source/'empty').mkdir()
        self.write(source,'same.txt','same'); self.write(source,'nested/replace.txt','new'); self.write(source,'nested/new.txt','added')
        destination=self.base/'chosen-location'; destination.mkdir()
        target=destination/'Bundle'; target.mkdir(); (target/'nested').mkdir()
        self.write(target,'same.txt','same'); self.write(target,'nested/replace.txt','old')
        self.write(target,'keep.txt','receiver-only'); self.write(destination,'sibling/untouched.txt','outside selected folder')
        source_manifest=scan_directory(source)
        self.assertEqual(source_manifest['Bundle']['kind'],'dir')
        self.assertIn('Bundle/empty',source_manifest)
        self.assertTrue((target/'keep.txt').is_file())
        self.service.config['projects']={}
        plan=build_plan(source_manifest,{},['Bundle'])
        response=self.client.call('POST','/jobs',{'kind':'single-directory','direction':'push','plan':plan,
            'directory_name':'Bundle','requester':'测试 A'})
        job_id=response['id']
        self.assertEqual(self.client.call('GET',f'/jobs/{job_id}')['state'],'waiting')
        self.service.approve(job_id,str(destination))
        status=self.client.call('GET',f'/jobs/{job_id}')
        allowed=set(status['copy_paths'])
        approved_plan=dict(plan)
        approved_plan['actions']=[action for action in plan['actions']
                                  if action['op']!='copy' or action['path'] in allowed]
        self.assertNotIn('Bundle/same.txt',[action['path'] for action in approved_plan['actions']])
        self.assertNotIn('Bundle/keep.txt',[action['path'] for action in approved_plan['actions']])
        result=transfer(self.client,job_id,approved_plan,'push',source.parent,self.base/'sender-data',status['grant'])
        self.assertEqual(result['state'],'complete')
        self.assertEqual((target/'nested/replace.txt').read_text('utf-8'),'new')
        self.assertEqual((target/'nested/new.txt').read_text('utf-8'),'added')
        self.assertTrue((target/'empty').is_dir())
        self.assertEqual((target/'keep.txt').read_text('utf-8'),'receiver-only')
        self.assertEqual((destination/'sibling/untouched.txt').read_text('utf-8'),'outside selected folder')
        restore(self.data/'backups'/job_id/'journal.json')
        self.assertEqual((target/'nested/replace.txt').read_text('utf-8'),'old')
        self.assertFalse((target/'nested/new.txt').exists())
        self.assertFalse((target/'empty').exists())
        self.assertEqual((target/'keep.txt').read_text('utf-8'),'receiver-only')
    def test_selected_directory_scan_never_walks_siblings_or_missing_counterpart(self):
        destination=self.base/'target-root'; destination.mkdir()
        chosen=destination/'chosen'; chosen.mkdir(); self.write(chosen,'nested/file.txt','selected')
        self.write(destination,'sibling/large.bin','unrelated')
        with patch('lansync.core.scan',wraps=scan) as walker:
            manifest=scan_selected_directory(destination,'chosen')
        self.assertIn('chosen/nested/file.txt',manifest)
        self.assertEqual(walker.call_count,1)
        self.assertEqual(Path(walker.call_args.args[0]),chosen)
        with patch('lansync.core.scan',wraps=scan) as walker:
            self.assertEqual(scan_selected_directory(destination,'missing'),{})
        walker.assert_not_called()
    def test_standalone_directory_request_rejects_path_escape(self):
        source=self.a/'Bundle'; source.mkdir(); self.write(source,'item.txt','value')
        plan=build_plan(scan_directory(source),{},['Bundle'])
        with self.assertRaises(SyncError):
            self.client.call('POST','/jobs',{'kind':'single-directory','direction':'push','plan':plan,
                'directory_name':'../outside','requester':'测试 A'})
    def test_multi_file_transfer_reuses_one_tls_connection(self):
        self.write(self.a,'first.txt','one'); self.write(self.a,'nested/second.txt','two')
        jid,plan=self.request(); self.service.approve(jid)
        status=self.client.call('GET',f'/jobs/{jid}')
        before=self.client._connection_count
        result=transfer(self.client,jid,plan,'push',self.a,self.base/'adata',status['grant'])
        self.assertEqual(result['state'],'complete')
        self.assertEqual(self.client._connection_count-before,1)
        self.assertEqual((self.b/'nested/second.txt').read_text('utf-8'),'two')
    def test_file_routes_raise_server_socket_timeout_for_both_directions(self):
        received=[]; sent=[]
        original_receive=Service.receive; original_send=Service.send_file
        def check_receive(service,handler,*args):
            received.append(handler.connection.gettimeout())
            return original_receive(service,handler,*args)
        def check_send(service,handler,*args):
            sent.append(handler.connection.gettimeout())
            return original_send(service,handler,*args)
        source=self.write(self.a,'upload.bin','upload')
        jid,plan=self.request(); self.service.approve(jid); grant=self.service.status(jid)['grant']
        with patch.object(Service,'receive',new=check_receive):
            self.client.call('PUT',f'/jobs/{jid}/file?path=upload.bin',upload=source,
                             expected=plan['source']['upload.bin'],grant=grant,timeout=FILE_TRANSFER_TIMEOUT)
        self.client.call('POST',f'/jobs/{jid}/commit',grant=grant)
        self.write(self.b,'download.bin','download')
        jid,plan=self.request('pull'); self.service.approve(jid); grant=self.service.status(jid)['grant']
        action=next(item for item in plan['actions'] if item['op']=='copy')
        with patch.object(Service,'send_file',new=check_send):
            self.client.call('GET',f'/jobs/{jid}/file?path=download.bin',
                             download=self.base/'downloaded.bin',expected=action['after'],
                             grant=grant,timeout=FILE_TRANSFER_TIMEOUT)
        self.assertEqual(received,[FILE_TRANSFER_TIMEOUT])
        self.assertEqual(sent,[FILE_TRANSFER_TIMEOUT])
    def test_large_parallel_transfer_retries_a_mid_file_disconnect(self):
        chunk=(b'LAN project sync transfer recovery\n' * 40000)
        for direction in ('push','pull'):
            source=self.a if direction=='push' else self.b
            for index in range(5):
                (source/f'{direction}-{index}.bin').write_bytes(chunk)
            jid,plan=self.request(direction); self.service.approve(jid)
            grant=self.client.call('GET',f'/jobs/{jid}')['grant']
            original_call=Client.call; interrupted=[False]; gate=threading.Lock(); reports=[]
            method='PUT' if direction=='push' else 'GET'
            def interrupt_one_file(client,call_method,route,*args,**kwargs):
                should_interrupt=False
                if call_method==method and route.startswith(f'/jobs/{jid}/file?'):
                    with gate:
                        if not interrupted[0]:
                            interrupted[0]=True; should_interrupt=True
                if should_interrupt:
                    self.assertEqual(kwargs.get('timeout'),FILE_TRANSFER_TIMEOUT)
                    report=kwargs.get('progress')
                    def report_then_disconnect(count):
                        if report: report(count)
                        raise SyncError('模拟的大文件连接中断') from ConnectionResetError(10053,'connection aborted')
                    kwargs['progress']=report_then_disconnect
                return original_call(client,call_method,route,*args,**kwargs)
            with patch.object(Client,'call',new=interrupt_one_file):
                result=transfer(self.client,jid,plan,direction,self.a,self.base/'adata',grant,
                                parallel_files=3,progress=lambda *event:reports.append(event))
            self.assertTrue(interrupted[0])
            self.assertEqual(result['state'],'complete')
            self.assertTrue(equivalent(scan(self.a),scan(self.b)))
            byte_events=[event for event in reports if len(event)==4]
            self.assertTrue(byte_events)
            self.assertLessEqual(max(event[0] for event in byte_events),byte_events[0][1])
            self.assertEqual(byte_events[-1][0],byte_events[-1][1])
    def test_interrupted_receive_removes_partial_staging_file(self):
        source=self.write(self.a,'partial.bin','payload')
        jid,plan=self.request(); self.service.approve(jid)
        grant=self.service.status(jid)['grant']; staged=transfer_stage_path(self.b,'partial.bin',jid)
        class InterruptedBody:
            def read(self,size): return b''
        handler=SimpleNamespace(headers={'X-Grant':grant},rfile=InterruptedBody(),reply=lambda *args:None)
        with self.assertRaisesRegex(SyncError,'传输中断'):
            self.service.receive(handler,jid,'partial.bin',source.stat().st_size,plan['source']['partial.bin']['sha256'])
        self.assertFalse(staged.with_name(staged.name+'.partial').exists())
        self.assertEqual(self.service.jobs[jid]['busy'],0)
    def test_push_streams_to_project_volume_then_atomically_promotes_without_copy(self):
        self.write(self.a,'nested/result.bin','new file bytes')
        old=self.write(self.b,'nested/result.bin','old file bytes')
        jid,plan=self.request(); self.service.approve(jid)
        grant=self.service.status(jid)['grant']
        staged=transfer_stage_path(self.b,'nested/result.bin',jid)
        self.assertEqual(staged.parent.parent,transfer_stage_dir(self.b,jid))
        self.client.call('PUT',f'/jobs/{jid}/file?path=nested%2Fresult.bin',upload=self.a/'nested/result.bin',
                         expected=plan['source']['nested/result.bin'],grant=grant)
        self.assertEqual(old.read_text('utf-8'),'old file bytes')
        self.assertEqual(staged.read_text('utf-8'),'new file bytes')
        self.assertFalse(any('.lps-transfer-' in name for name in scan(self.b)))
        with patch('lansync.core.shutil.copyfile',side_effect=AssertionError('commit must not recopy received data')):
            self.service.commit(jid,grant)
        self.assertEqual(old.read_text('utf-8'),'new file bytes')
        self.assertFalse(transfer_stage_dir(self.b,jid).exists())
        self.assertEqual((self.data/'backups'/jid/'old/nested/result.bin').read_text('utf-8'),'old file bytes')
    def test_many_small_files_transfer_concurrently_with_a_worker_limit(self):
        for i in range(32): self.write(self.a,f'small/{i:03}.txt',f'内容 {i}')
        jid,plan=self.request(); self.service.approve(jid)
        status=self.client.call('GET',f'/jobs/{jid}')
        active=maximum=0; gate=threading.Lock()
        begin_io=self.service.begin_io; end_io=self.service.end_io
        def measured_begin(job,name):
            nonlocal active,maximum
            begin_io(job,name)
            with gate:
                active+=1; maximum=max(maximum,active)
            time.sleep(.04)
        def measured_end(job,name):
            nonlocal active
            try: end_io(job,name)
            finally:
                with gate: active-=1
        self.service.begin_io=measured_begin; self.service.end_io=measured_end
        result=transfer(self.client,jid,plan,'push',self.a,self.base/'adata',status['grant'],parallel_files=2)
        self.assertEqual(result['state'],'complete')
        self.assertGreater(maximum,1)
        self.assertLessEqual(maximum,2)
        self.assertTrue(equivalent(scan(self.a),scan(self.b)))
    def test_many_small_files_pull_concurrently_with_a_worker_limit(self):
        for i in range(32): self.write(self.b,f'small/{i:03}.txt',f'对端内容 {i}')
        jid,plan=self.request('pull'); self.service.approve(jid)
        status=self.client.call('GET',f'/jobs/{jid}')
        active=maximum=0; gate=threading.Lock()
        begin_io=self.service.begin_io; end_io=self.service.end_io
        def measured_begin(job,name):
            nonlocal active,maximum
            begin_io(job,name)
            with gate:
                active+=1; maximum=max(maximum,active)
            time.sleep(.04)
        def measured_end(job,name):
            nonlocal active
            try: end_io(job,name)
            finally:
                with gate: active-=1
        self.service.begin_io=measured_begin; self.service.end_io=measured_end
        result=transfer(self.client,jid,plan,'pull',self.a,self.base/'adata',status['grant'],parallel_files=2)
        self.assertEqual(result['state'],'complete')
        self.assertGreater(maximum,1)
        self.assertLessEqual(maximum,2)
        self.assertTrue(equivalent(scan(self.a),scan(self.b)))
    def test_change_between_preview_and_approval(self):
        self.write(self.a,'a.txt','新'); self.write(self.b,'a.txt','旧'); jid,plan = self.request()
        self.write(self.b,'a.txt','审批前已改')
        with self.assertRaises(SyncError): self.service.approve(jid)
        self.assertEqual((self.b/'a.txt').read_text('utf-8'),'审批前已改')
    def test_project_request_defers_target_rescan_until_approval(self):
        self.write(self.a,'a.txt','本机版本'); self.write(self.b,'a.txt','对端版本')
        local=scan(self.a); remote=self.client.manifest('project')
        plan=build_plan(local,remote,[''])
        request={'project':'project','direction':'push','plan':plan,'requester':'测试 A'}
        with patch.object(self.service,'scan_project',wraps=self.service.scan_project) as scan_target:
            response=self.client.call('POST','/jobs',request,timeout=1800)
            self.assertEqual(scan_target.call_count,0)
            self.write(self.b,'a.txt','审批前已改')
            with self.assertRaises(SyncError): self.service.approve(response['id'])
            self.assertEqual(scan_target.call_count,1)
        self.assertEqual((self.b/'a.txt').read_text('utf-8'),'审批前已改')
    def test_job_submission_request_id_is_idempotent(self):
        self.write(self.a,'a.txt','本机版本'); self.write(self.b,'a.txt','对端版本')
        local=scan(self.a); remote=self.client.manifest('project')
        plan=build_plan(local,remote,[''])
        request={'project':'project','direction':'push','plan':plan,'requester':'测试 A',
                 'requester_id':'sender','request_id':'a'*32}
        first=self.client.call('POST','/jobs',request)
        second=self.client.call('POST','/jobs',request)
        self.assertEqual(first['id'],second['id'])
        self.assertEqual(sum(job.get('request_id')=='a'*32 for job in self.service.jobs.values()),1)
    def test_job_submission_retries_transient_connection_abort_once(self):
        attempts=[]
        def fail_once(*args,**kwargs):
            attempts.append(1)
            if len(attempts)==1:
                try: raise ConnectionAbortedError(10053,'connection aborted')
                except OSError as cause: raise SyncError('连接或传输中断') from cause
            return {'id':'accepted-on-retry'}
        with patch.object(self.client,'_call_locked',side_effect=fail_once):
            result=self.client.call('POST','/jobs',{'request_id':'b'*32})
        self.assertEqual(result['id'],'accepted-on-retry')
        self.assertEqual(len(attempts),2)
        self.client.idempotent_jobs=False
        attempts.clear()
        with patch.object(self.client,'_call_locked',side_effect=fail_once):
            with self.assertRaises(SyncError):
                self.client.call('POST','/jobs',{'request_id':'b'*32})
        self.assertEqual(len(attempts),1)
    def test_change_after_approval_prevents_commit(self):
        self.write(self.a,'a.txt','新'); self.write(self.b,'a.txt','旧'); jid,plan = self.request()
        self.service.approve(jid); grant = self.service.status(jid)['grant']; self.write(self.b,'a.txt','批准后改')
        with self.assertRaises(SyncError): transfer(self.client,jid,plan,'push',self.a,self.base/'adata',grant)
        self.assertEqual((self.b/'a.txt').read_text('utf-8'),'批准后改')
    def test_source_mutation_and_cancel_leave_target_untouched(self):
        self.write(self.a,'a.txt','新版'); self.write(self.b,'a.txt','旧版'); jid,plan = self.request()
        self.service.approve(jid); grant = self.service.status(jid)['grant']; self.write(self.a,'a.txt','变动')
        with self.assertRaises(SyncError): transfer(self.client,jid,plan,'push',self.a,self.base/'adata',grant)
        self.assertEqual((self.b/'a.txt').read_text('utf-8'),'旧版')
        jid,plan = self.request(); self.service.approve(jid); cancel = threading.Event(); cancel.set()
        with self.assertRaises(SyncError): transfer(self.client,jid,plan,'push',self.a,self.base/'adata',self.service.status(jid)['grant'],cancel=cancel)
        self.assertEqual((self.b/'a.txt').read_text('utf-8'),'旧版')
    def test_mid_apply_cancel_rolls_back(self):
        self.write(self.a,'a.txt','新 a'); self.write(self.a,'b.txt','新 b'); self.write(self.b,'a.txt','旧 a'); self.write(self.b,'b.txt','旧 b')
        before = scan(self.b); plan = build_plan(scan(self.a),before,['']); cancel = threading.Event()
        with self.assertRaises(SyncError):
            apply(self.b,plan,self.a,self.data/'backup',cancel=cancel,progress=lambda *args:cancel.set())
        self.assertTrue(equivalent(before,scan(self.b)))
        self.assertEqual(json.loads((self.data/'backup/journal.json').read_text('utf-8'))['state'],'rolled_back')
    def test_apply_journal_writes_stay_bounded_and_legacy_restore_still_works(self):
        for index in range(40): self.write(self.a,f'items/{index}.txt',str(index))
        plan=build_plan(scan(self.a),scan(self.b),[''])
        import lansync.core as core
        original=core.atomic_json; states=[]
        def count_writes(path,value):
            if Path(path).name=='journal.json': states.append(value['state'])
            return original(path,value)
        with patch('lansync.core.atomic_json',side_effect=count_writes):
            record=Path(apply(self.b,plan,self.a,self.data/'bounded'))
        self.assertEqual(states,['applying','complete'])
        header=json.loads(record.read_text('utf-8'))
        self.assertEqual(header['applied_count'],len(plan['actions']))
        self.assertNotIn('plan',header)
        legacy=read_journal(record); legacy.pop('format')
        core.atomic_json(record,legacy)
        (record.parent/'operations.jsonl').unlink(); (record.parent/'plan.json').unlink()
        restore(record)
        self.assertEqual(scan(self.b),{})
    def test_crash_recovery_replays_intents_and_ignores_incomplete_last_record(self):
        self.write(self.a,'one.txt','new one'); self.write(self.a,'two.txt','new two')
        self.write(self.b,'one.txt','old one'); before=scan(self.b)
        plan=build_plan(scan(self.a),before,['']); folder=self.data/'crashed'
        def crash(done,total,path): raise SystemExit('simulated process termination')
        with self.assertRaises(SystemExit): apply(self.b,plan,self.a,folder,progress=crash)
        record=folder/'journal.json'
        with open(folder/'operations.jsonl','ab') as stream: stream.write(b'{"action":')
        self.assertEqual(len(read_journal(record)['applied']),1)
        restore(record)
        self.assertTrue(equivalent(before,scan(self.b)))
    def test_corrupt_journal_plan_cannot_modify_destination(self):
        self.write(self.a,'one.txt','new one'); plan=build_plan(scan(self.a),{},[''])
        record=Path(apply(self.b,plan,self.a,self.data/'corrupted'))
        before=scan(self.b); (record.parent/'plan.json').write_bytes(b'{}')
        with self.assertRaisesRegex(SyncError,'恢复计划损坏'): restore(record)
        self.assertTrue(equivalent(before,scan(self.b)))
    def test_cancelled_approval_releases_project_lock_and_preserves_target(self):
        self.write(self.a,'one.txt','new one'); before=scan(self.b)
        jid,_=self.request(); self.service.jobs[jid]['cancel'].set()
        with self.assertRaises(SyncError): self.service.approve(jid)
        self.assertNotIn('project',self.service.project_locks)
        self.assertTrue(equivalent(before,scan(self.b)))
    def test_metadata_and_parent_path_conflicts_are_rejected(self):
        manifest={'data':{'kind':'file','size':1,'sha256':'a'*64,'mtime_ns':0},
                  'data/item.txt':{'kind':'file','size':1,'sha256':'b'*64,'mtime_ns':0}}
        with self.assertRaisesRegex(SyncError,'父路径类型冲突'): validate_plan(build_plan(manifest,{},['']))
        item={'kind':'file','size':True,'sha256':'a'*64,'mtime_ns':0}
        with self.assertRaisesRegex(SyncError,'元数据'): validate_plan(build_plan({'item.txt':item},{},['']))
    def test_restore_refuses_later_edits(self):
        self.write(self.a,'a.txt','新'); self.write(self.b,'a.txt','旧'); jid,plan = self.request(); self.sync(jid,plan)
        self.write(self.b,'a.txt','后续工作')
        with self.assertRaises(SyncError): restore(self.data/'backups'/jid/'journal.json')
        self.assertEqual((self.b/'a.txt').read_text('utf-8'),'后续工作')
    def test_empty_source_mirror_and_type_conflict(self):
        self.write(self.b,'del.txt','删除'); jid,plan = self.request(mirror=True); self.sync(jid,plan)
        self.assertEqual(scan(self.b),{})
        self.write(self.a,'dir','file'); (self.b/'dir').mkdir()
        with self.assertRaises(SyncError): build_plan(scan(self.a),scan(self.b),[''])
    def test_tampered_plan_and_unapproved_path(self):
        self.write(self.a,'a.txt','new'); self.write(self.a,'b.txt','other'); jid,plan = self.request(select=['a.txt'])
        self.service.approve(jid); grant = self.service.status(jid)['grant']
        with self.assertRaises(SyncError): self.client.call('PUT',f'/jobs/{jid}/file?path=b.txt',upload=self.a/'b.txt',expected=scan(self.a)['b.txt'],grant=grant)
        self.assertFalse((self.b/'b.txt').exists())
        plan['actions'][0]['path'] = '../escape'
        with self.assertRaises(SyncError): self.client.call('POST','/jobs',{'project':'project','direction':'push','plan':plan})
    def test_parent_creation_for_single_selected_file(self):
        self.write(self.a,'one/two/a.txt','child'); jid,plan = self.request(select=['one/two/a.txt']); self.sync(jid,plan)
        self.assertTrue((self.b/'one/two/a.txt').exists()); restore(self.data/'backups'/jid/'journal.json')
        self.assertEqual(scan(self.b),{})
    def test_excluded_children_survive_mirror(self):
        self.write(self.b,'extras/keep.tmp','keep'); self.write(self.b,'extras/delete.txt','delete')
        plan = build_plan(scan(self.a,['*.tmp']),scan(self.b,['*.tmp']),[''],True)
        apply(self.b,plan,self.a,self.data/'backup',patterns=['*.tmp'])
        self.assertEqual((self.b/'extras/keep.tmp').read_text('utf-8'),'keep'); self.assertFalse((self.b/'extras/delete.txt').exists())
    def test_rejecting_waiting_job_does_not_release_other_job_lock(self):
        self.write(self.a,'a.txt','new')
        first,plan = self.request(); second,_ = self.request(); third,_ = self.request()
        self.service.approve(first); self.service.cancel(second,reject=True)
        self.assertIn('project',self.service.project_locks)
        with self.assertRaises(SyncError): self.service.approve(third)
        self.service.cancel(first); self.assertNotIn('project',self.service.project_locks)
        self.service.approve(third)
    def test_backup_corruption_is_detected_before_restore(self):
        self.write(self.a,'a.txt','new'); self.write(self.b,'a.txt','old'); jid,plan=self.request(); self.sync(jid,plan)
        self.write(self.data/'backups'/jid/'old','a.txt','corrupt')
        with self.assertRaises(SyncError): restore(self.data/'backups'/jid/'journal.json')
        self.assertEqual((self.b/'a.txt').read_text('utf-8'),'new')
    def test_source_exclusions_are_applied_to_target_mirror(self):
        self.write(self.a,'keep.tmp','source excluded'); self.write(self.b,'keep.tmp','target preserved')
        self.write(self.a,'a.txt','new'); self.write(self.b,'extra.txt','delete')
        rules=['*.tmp']; plan=build_plan(scan(self.a,rules),self.client.manifest('project',rules),[''],True)
        jid=self.client.call('POST','/jobs',{'project':'project','direction':'push','plan':plan,'excludes':rules})['id']
        self.sync(jid,plan)
        self.assertEqual((self.b/'keep.tmp').read_text('utf-8'),'target preserved'); self.assertFalse((self.b/'extra.txt').exists())

class DiscoveryTests(unittest.TestCase):
    def packet(self,key):
        msg={'id':'peer','name':'笔记本','port':47831,'time':1000}
        return {'data':msg,'mac':hmac.new(key,canonical(msg),hashlib.sha256).hexdigest()}
    def test_matching_pairing_code_identifies_verified_device(self):
        key=key_for('device-pairing-code'); result=discovery_identity(self.packet(key),key,'own',1000)
        self.assertTrue(result['verified'])
    def test_unicast_discovery_reply_is_signed_and_marked(self):
        key=key_for('device-pairing-code')
        packet=json.loads(discovery_packet({'id':'peer','name':'笔记本','port':47831},key,reply=True,now=1000))
        result=discovery_identity(packet,key,'own',1000)
        self.assertTrue(result['verified']); self.assertTrue(result['reply'])
    def test_other_code_reveals_only_unverified_identity(self):
        result=discovery_identity(self.packet(key_for('other-code')),key_for('own-code'),'own',1000)
        self.assertEqual(result['name'],'笔记本'); self.assertFalse(result['verified'])
    def test_malformed_discovery_does_not_break_listener(self):
        key=key_for('code')
        for packet in ([],{}, {'data':[]},{'data':{'id':'x'}}, {'data':{'id':'x','name':'N','port':-1,'time':1000}}):
            self.assertIsNone(discovery_identity(packet,key,'own',1000))
    def test_expired_or_own_announcement_is_ignored(self):
        key=key_for('code'); packet=self.packet(key)
        self.assertIsNone(discovery_identity(packet,key,'own',1030)); self.assertIsNone(discovery_identity(packet,key,'peer',1000))

class StorageTests(unittest.TestCase):
    def test_clear_data_removes_private_state_without_touching_projects(self):
        with tempfile.TemporaryDirectory() as temp:
            base=Path(temp); data=base/'app-data'; project=base/'project'
            data.mkdir(); project.mkdir()
            (data/'settings.json').write_text('{"x":1}',encoding='utf-8')
            (data/'activity.log').write_text('history',encoding='utf-8')
            (data/'backups').mkdir(); (data/'backups'/'backup.bin').write_bytes(b'old')
            (project/'source.py').write_text('keep',encoding='utf-8')
            clear_data_directory(data)
            self.assertEqual(list(data.iterdir()),[])
            self.assertEqual((project/'source.py').read_text('utf-8'),'keep')

    def test_clear_backups_by_project_or_all_without_touching_project_files(self):
        with tempfile.TemporaryDirectory() as temp:
            base=Path(temp); data=base/'app-data'; backups=data/'backups'
            first=base/'first-project'; second=base/'second-project'
            data.mkdir(); backups.mkdir(); first.mkdir(); second.mkdir()
            (first/'source.py').write_text('keep first',encoding='utf-8')
            (second/'source.py').write_text('keep second',encoding='utf-8')
            one=backups/'one'; (one/'old').mkdir(parents=True)
            (one/'journal.json').write_text(json.dumps({'root':str(first),'state':'complete'}),encoding='utf-8')
            (one/'old'/'source.py').write_text('old first',encoding='utf-8')
            two=backups/'two'; (two/'old').mkdir(parents=True)
            (two/'backup.json').write_text(json.dumps({'root':str(second)}),encoding='utf-8')
            (two/'old'/'source.py').write_text('old second',encoding='utf-8')
            self.assertEqual(clear_backups(data,first),1)
            self.assertFalse(one.exists()); self.assertTrue(two.exists())
            self.assertEqual(clear_backups(data),1)
            self.assertEqual(list(backups.iterdir()),[])
            self.assertEqual((first/'source.py').read_text('utf-8'),'keep first')
            self.assertEqual((second/'source.py').read_text('utf-8'),'keep second')

    def test_stale_transfer_folder_is_cleaned_only_for_registered_projects(self):
        with tempfile.TemporaryDirectory() as temp:
            base=Path(temp); data=base/'app-data'; root=base/'project'
            data.mkdir(); root.mkdir(); jid='a'*32
            staged=register_transfer_stage(data,jid,root,{'actions':[]})
            (staged/'partial.bin').write_bytes(b'partial')
            cleanup_stale_transfer_stages(data,{'project':{'path':str(root)}})
            self.assertFalse(staged.exists())
            self.assertFalse((data/'staging'/jid).exists())

class ProjectChoiceTests(unittest.TestCase):
    def test_project_duplicate_uses_canonical_path_not_folder_name(self):
        with tempfile.TemporaryDirectory() as temp:
            root=Path(temp); first=root/'one'/'DMSFusion'; second=root/'two'/'DMSFusion'
            first.mkdir(parents=True); second.mkdir(parents=True)
            projects=[{'id':'one','name':'DMSFusion','path':str(second)}]
            self.assertFalse(project_path_duplicate(first,projects))
            self.assertTrue(project_path_duplicate(first,[*projects,{'id':'same','path':str(first)}]))

    def test_similar_remote_names_keep_a_stable_id_for_each_display_label(self):
        projects=[{'id':'remote-one','name':' DMSFusion '},{'id':'remote-two','name':'DMSFusion'}]
        labels,ids=project_choice_options(projects)
        self.assertEqual(ids,['remote-one','remote-two'])
        self.assertEqual(len({label.casefold() for label in labels}),2)
        self.assertEqual(project_id_for_choice(labels[0],labels,ids),'remote-one')
        self.assertEqual(project_id_for_choice(labels[1],labels,ids),'remote-two')
        self.assertIsNone(project_id_for_choice('DMSFusion',labels,ids))

    def test_duplicate_local_names_are_disambiguated_even_with_the_same_parent(self):
        projects=[
            {'id':'local-one','name':'Fusion','path':'C:/work/project-one'},
            {'id':'local-two','name':'Fusion','path':'C:/work/project-two'},
        ]
        labels,ids=project_choice_options(projects)
        self.assertEqual(ids,['local-one','local-two'])
        self.assertEqual(len({label.casefold() for label in labels}),2)
        self.assertEqual(project_id_for_choice(labels[1],labels,ids),'local-two')

class ConfigurationTests(unittest.TestCase):
    def test_old_implicit_parallel_default_is_migrated_but_saved_choice_is_kept(self):
        old_default={'parallel_files':4}
        migrate_config(old_default)
        self.assertEqual(old_default['parallel_files'],16)
        saved_choice={'parallel_files':4,'parallel_files_custom':True}
        migrate_config(saved_choice)
        self.assertEqual(saved_choice['parallel_files'],4)
        custom_value={'parallel_files':8}
        migrate_config(custom_value)
        self.assertEqual(custom_value['parallel_files'],8)

class FavoriteTests(unittest.TestCase):
    def test_favorite_follows_device_id_after_address_change(self):
        device={'id':'peer-stable-id'}
        old='192.168.1.20:47831'; new='192.168.1.44:47831'
        self.assertTrue(is_favorite([old],new,device,{old:'peer-stable-id'}))
        self.assertEqual(favorite_identifier(new,device),'id:peer-stable-id')
        self.assertTrue(is_favorite(['id:peer-stable-id'],new,device))
        self.assertFalse(is_favorite([old],new,device,{}))

class ReservedFilenameTests(unittest.TestCase):
    def test_reserved_entries_are_skipped_without_stat_or_recursion(self):
        from lansync.core import ScanManifest, relative
        from contextlib import nullcontext
        with tempfile.TemporaryDirectory() as temp:
            root=Path(temp)
            (root/'keep.txt').write_text('keep',encoding='utf-8')
            original=os.scandir
            with original(root) as listing: entries=list(listing)
            def fail(**kwargs): raise AssertionError('Reserved entry must never be accessed')
            bad=[SimpleNamespace(name=name,path=str(root/name),stat=fail) for name in ('NUL','CON.txt','COM¹','LPT9.log')]
            with patch('lansync.core.os.scandir',return_value=nullcontext(iter(entries+bad))):
                manifest=scan(root)
            self.assertIsInstance(manifest,ScanManifest)
            self.assertEqual(list(manifest),['keep.txt'])
            self.assertEqual(manifest.skipped_names,['NUL','CON.txt','COM¹','LPT9.log'])
            for name in manifest.skipped_names:
                with self.assertRaisesRegex(SyncError,name.replace('.',r'\.')): relative(name)
            with patch('lansync.core.os.scandir',return_value=nullcontext(iter(bad))):
                excluded_manifest=scan(root,patterns=['NUL','CON.txt','COM¹','LPT9.log'])
            self.assertEqual(excluded_manifest.skipped_names,[])
    def test_directory_send_preserves_skipped_relative_paths(self):
        from lansync.core import ScanManifest
        with tempfile.TemporaryDirectory() as temp:
            root=Path(temp); (root/'Bundle').mkdir()
            with patch('lansync.core.scan',return_value=ScanManifest({},skipped_names=['nested/NUL'])):
                manifest=scan_selected_directory(root,'Bundle')
            self.assertEqual(manifest.skipped_names,['Bundle/nested/NUL'])
    def test_successful_manual_reconnect_clears_disconnected_marker(self):
        from lansync.modern import ModernApp
        app=SimpleNamespace(disconnected_addresses={'host:1234'},disconnected_sessions={'host:1234':'old'},
                            config={},save=lambda:None)
        ModernApp.remember_connected_peer(app,'host:1234',{'id':'peer'})
        self.assertEqual(app.disconnected_addresses,set())
        self.assertEqual(app.disconnected_sessions,{})

class ReverseConnectionTests(unittest.TestCase):
    def setUp(self):
        from lansync.modern import ModernApp
        self.app_class=ModernApp
        class Value:
            def __init__(self): self.value=''
            def set(self,value): self.value=value
        class Widget:
            def configure(self,**kwargs): self.state=kwargs.get('state')
        self.peer={'id':'peer','host':'127.0.0.1','port':48000,'session':'s'*32}
        self.info={'id':'peer','name':'Peer','projects':[]}
        record={'connection_session':'s'*32,'connection_seen':time.time()}
        self.service=SimpleNamespace(lock=threading.RLock(),discovered={'peer':record})
        self.controller=SimpleNamespace(service=self.service,client=None,peer_info=None,busy=False,
            active_job=None,disconnected_addresses=set(),address=Value(),peer_text=Value(),
            send_target_text=Value(),send_file_button=Widget(),send_directory_button=Widget(),
            send_connect_button=Widget(),clear_remote_options=lambda:None,invalidate=lambda:None,
            update_work_state=lambda:None)
        self.controller.connected_visual=lambda:self.app_class.refresh_send_state(self.controller)
    def ready(self):
        self.app_class.reverse_connected(self.controller,self.peer,object(),self.info,'s'*32,self.service)
    def test_reverse_connection_enables_both_send_buttons_with_shared_session(self):
        self.ready()
        self.assertEqual(self.controller.peer_info,self.info)
        self.assertEqual(self.controller.connection_session,'s'*32)
        self.assertEqual(self.controller.send_file_button.state,'normal')
        self.assertEqual(self.controller.send_directory_button.state,'normal')
        self.assertEqual(self.controller.send_target_text.value,'已连接 · Peer')
    def test_busy_or_active_transfer_defers_reverse_connection(self):
        for key in ('busy','active_job'):
            setattr(self.controller,key,True); self.ready()
            self.assertIsNone(self.controller.client)
            self.assertEqual(self.controller.pending_reverse_peer,self.peer)
            setattr(self.controller,key,False)
    def test_reverse_connection_never_replaces_selected_device(self):
        selected=object();self.controller.client=selected;self.ready()
        self.assertIs(self.controller.client,selected)
    def test_stale_or_disconnected_session_cannot_attach(self):
        self.service.discovered['peer']['connection_session']='old'*10;self.ready()
        self.assertIsNone(self.controller.client)
        self.service.discovered['peer']['connection_session']='s'*32
        self.service.discovered['peer']['connection_seen']=time.time()-CONNECTION_TTL-1
        self.ready();self.assertIsNone(self.controller.client)
    def test_settings_restart_and_manual_disconnect_reject_pending_result(self):
        self.controller.service=object();self.ready();self.assertIsNone(self.controller.client)
        self.controller.service=self.service;self.controller.disconnected_addresses.add('127.0.0.1:48000')
        self.ready();self.assertIsNone(self.controller.client)
    def test_incoming_disconnect_handles_independently_started_session(self):
        self.controller.peer_info=self.info;self.controller.connection_session='local-session'
        record=self.service.discovered['peer'];record.pop('connection_session');record.pop('connection_seen')
        calls=[];self.controller.peer_heartbeat_result=lambda *args:calls.append(args)
        self.app_class.peer_disconnected(self.controller,{'id':'peer','session':'s'*32})
        self.assertEqual(calls,[('local-session',False)])
    def test_delayed_disconnect_does_not_clear_a_new_connection(self):
        self.controller.peer_info=self.info;self.controller.connection_session='new-session'
        calls=[];self.controller.peer_heartbeat_result=lambda *args:calls.append(args)
        self.app_class.peer_disconnected(self.controller,{'id':'peer','session':'old-session'})
        self.assertEqual(calls,[])

if __name__ == '__main__': unittest.main()
