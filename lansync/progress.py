"""Bounded progress relay on a dedicated TLS connection, independent of file I/O."""
import threading
import time
import uuid
from .network import Client

class ProgressRelay:
    def __init__(self,client,service,receive):
        self.client=client; self.service=service; self.receive=receive
        self.started=time.monotonic(); self.task_id=uuid.uuid4().hex
        self.lock=threading.Lock(); self.stop=threading.Event(); self.thread=None
        self.latest={'phase':'request','done':0,'total':0,'path':'','speed':0,'task_id':self.task_id}
        self.last_remote=0
    def publish(self,phase,done=0,total=0,path='',speed=0):
        with self.lock:
            self.latest=dict(task_id=self.task_id,phase=phase,done=max(0,int(done)),total=max(0,int(total)),
                             path=str(path)[:4096],speed=max(0,speed))
    def __enter__(self):
        if getattr(self.client,'phase_progress',False):
            self.thread=threading.Thread(target=self.run,daemon=True,name='lps-progress')
            self.thread.start()
        return self
    def run(self):
        peer=Client(self.client.host,self.client.port,self.service.config['code'])
        peer.fingerprint=self.client.fingerprint
        with peer.reuse_connection():
            while not self.stop.is_set():
                try:
                    with self.lock: value=dict(self.latest)
                    peer.call('POST','/progress',value,timeout=2)
                    remote=peer.call('GET','/progress',timeout=2)
                    stamp=remote.get('updated',0)
                    if remote.get('age',float('inf'))<=time.monotonic()-self.started+2 and stamp>self.last_remote:
                        self.last_remote=stamp
                        if remote.get('phase') not in ('idle','complete','transfer'):
                            self.receive(remote)
                except Exception: pass
                self.stop.wait(.5)
            try:
                peer.call('POST','/progress',dict(task_id=self.task_id,phase='idle',done=0,total=0,path='',speed=0),timeout=2)
            except Exception: pass
    def __exit__(self,*args):
        self.stop.set()
        if self.thread: self.thread.join(3)
