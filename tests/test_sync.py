import json
import hashlib
import hmac
import gzip
import os
import tempfile
import threading
import time
import unittest
from unittest.mock import patch
from pathlib import Path
from lansync.core import (scan, scan_file, scan_selected_file, build_plan, apply, restore, SyncError, safe_path,
                          digest_file, equivalent, canonical, ManifestCache)
from lansync.network import (Service, Client, transfer, discovery_identity, discovery_packet,
                             connection_active, CONNECTION_TTL, MAX_PARALLEL_FILES,
                             DEFAULT_PARALLEL_FILES, configured_parallel_files, key_for,
                             register_transfer_stage, cleanup_stale_transfer_stages)
from lansync.storage import clear_data_directory, clear_backups
from lansync.favorites import favorite_identifier, is_favorite
from lansync.project_choices import project_choice_options, project_id_for_choice, project_path_duplicate
from lansync.core import transfer_stage_dir, transfer_stage_path
from lansync.gui import migrate_config

class SyncTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(); self.base = Path(self.temp.name)
        self.a = self.base/'a'; self.b = self.base/'b'; self.data = self.base/'data'
        self.a.mkdir(); self.b.mkdir(); self.data.mkdir()
        self.service = Service(self.data,{'id':'b','name':'测试 B','code':'0123456789abcdef01234567',
                               'projects':{'project':{'name':'项目','path':str(self.b),'excludes':[]}}},port=0,discovery=False)
        self.client = Client('127.0.0.1',self.service.port,'0123456789abcdef01234567')
        self.assertEqual(self.client.info()['parallel_files'],DEFAULT_PARALLEL_FILES)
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
        self.assertIn(('peer-connected',{'id':'device-a','name':'测试 A','host':'127.0.0.1','port':49123}),notices)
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
    def test_keep_alive_reuses_one_tls_connection(self):
        before=self.client._connection_count
        with self.client.reuse_connection():
            self.assertEqual(self.client.info()['id'],'b')
            self.assertEqual(self.client.info()['id'],'b')
        self.assertEqual(self.client._connection_count-before,1)
        self.assertIsNone(self.client._session_connection)
    def test_large_remote_manifest_uses_authenticated_gzip_response(self):
        for i in range(100): self.write(self.b,f'group-{i//10}/item-{i:03}.txt',f'content {i}')
        with patch('lansync.network.gzip.compress',wraps=gzip.compress) as compress:
            manifest=self.client.manifest('project')
        self.assertEqual(sum(entry['kind']=='file' for entry in manifest.values()),100)
        compress.assert_called_once()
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
    def test_multi_file_transfer_reuses_one_tls_connection(self):
        self.write(self.a,'first.txt','one'); self.write(self.a,'nested/second.txt','two')
        jid,plan=self.request(); self.service.approve(jid)
        status=self.client.call('GET',f'/jobs/{jid}')
        before=self.client._connection_count
        result=transfer(self.client,jid,plan,'push',self.a,self.base/'adata',status['grant'])
        self.assertEqual(result['state'],'complete')
        self.assertEqual(self.client._connection_count-before,1)
        self.assertEqual((self.b/'nested/second.txt').read_text('utf-8'),'two')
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

if __name__ == '__main__': unittest.main()
