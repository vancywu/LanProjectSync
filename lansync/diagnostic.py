"""Isolated package self-check. Never touches registered user projects."""
import json
import tempfile
import traceback
import argparse
import socket
from pathlib import Path
import tkinter as tk
from .core import scan,build_plan,equivalent,restore,SyncError,atomic_json
from .network import Service,Client,transfer

def run(report):
    results=[]; service=None; root=None
    try:
        root=tk.Tk(); root.withdraw(); root.update()
        results.append('Tcl/Tk desktop runtime initialized')
        with tempfile.TemporaryDirectory(prefix='LanProjectSync-check-') as tmp:
            base=Path(tmp); a=base/'a'; b=base/'b'; a.mkdir(); b.mkdir()
            (a/'结果').mkdir(); (a/'结果/测试.txt').write_text('打包测试',encoding='utf-8')
            (a/'empty').mkdir(); (b/'old.txt').write_text('backup',encoding='utf-8')
            before=scan(b)
            code='packaged-diagnostic-0123456789'
            service=Service(base/'b-state',{'id':'b','name':'B','code':code,'projects':{'p':{'name':'P','path':str(b)}}},port=0,discovery=False)
            client=Client('127.0.0.1',service.port,code)
            assert client.info()['id']=='b'; results.append('TLS certificate / cryptography / authenticated connection passed')
            plan=build_plan(scan(a),client.manifest('p'),[''],True)
            jid=client.call('POST','/jobs',{'project':'p','direction':'push','plan':plan,'requester':'A'})['id']
            assert service.status(jid)['state']=='waiting'
            try:
                client.call('POST',f'/jobs/{jid}/commit',grant='unauthorized')
                raise AssertionError('unapproved commit accepted')
            except SyncError: pass
            results.append('Unapproved transfer rejected')
            service.approve(jid)
            transfer(client,jid,plan,'push',a,base/'a-state',service.status(jid)['grant'])
            assert equivalent(scan(a),scan(b)); results.append('Approved mirror transfer / unicode / empty directory / content hashes passed')
            restore(base/'b-state'/'backups'/jid/'journal.json')
            assert equivalent(before,scan(b)); results.append('Mirror backup and restore passed')
            service.close(); service=None
            from .modern import ModernApp as App
            with socket.socket() as sock:
                sock.bind(('127.0.0.1',0)); gui_port=sock.getsockname()[1]
            app=App(root,base/'gui-state',argparse.Namespace(name='隔离诊断',port=gui_port,no_discovery=True))
            try:
                root.update_idletasks()
                assert len(app.tabs.tabs())==5
                assert app._active_page is app.workspace
                assert len(app.settings_tool_buttons)==4
                assert hasattr(app,'clear_backups_button')
                assert all(button.grid_info() and button.winfo_reqheight()>=32 for button in app.settings_tool_buttons)
                app.parallel_var.set('3')
                assert app.apply_settings()
                assert app.config['parallel_files']==3
                assert app.workspace.grid_info()
                assert all(not page.grid_info() for page in app.pages if page is not app.workspace)
                for page in app.pages:
                    app.nav_buttons[page].invoke(); root.update_idletasks()
                    assert app._active_page is page
                    assert page.grid_info()
                    assert all(not other.grid_info() for other in app.pages if other is not page)
                app.show_page(app.workspace); root.update_idletasks()
                local_root=base/'mapped-projects'; first=local_root/'first'; second=local_root/'second'
                first.mkdir(parents=True); second.mkdir(parents=True)
                app.config['projects']={
                    'local-one':{'id':'local-one','name':'Fusion','path':str(first),'excludes':[]},
                    'local-two':{'id':'local-two','name':'Fusion','path':str(second),'excludes':[]},
                }
                app.config['mappings']={'peer-test':{'local-one':'remote-two','local-two':'remote-one'}}
                app.refresh_projects()
                project_values=list(app.local_choice.cget('values'))
                app.local_choice.configure(values=['项目一','项目二','项目三'])
                app.local_choice.current(0); app.local_choice._open_dropdown_menu(); root.update()
                assert app.local_choice._styled_popup is not None
                assert app.local_choice._styled_popup.winfo_width()==app.local_choice.winfo_width()
                assert len(app.local_choice._styled_options)==3
                assert app.local_choice._styled_popup.winfo_height()>=3*38
                assert all(option.cget('corner_radius')==8 for option in app.local_choice._styled_options)
                app.local_choice._close_styled_popup(); root.update_idletasks()
                app.local_choice.configure(values=[f'项目 {index}' for index in range(12)])
                app.local_choice._open_dropdown_menu(); root.update()
                scroll_frame=app.local_choice._styled_options_container
                assert len(app.local_choice._styled_options)==12
                assert scroll_frame._parent_canvas.yview()[1]<1
                scroll_frame._parent_canvas.yview_moveto(1); root.update_idletasks()
                assert scroll_frame._parent_canvas.yview()[0]>0
                app.local_choice._close_styled_popup()
                app.local_choice.configure(values=project_values); app.local_choice.current(0)
                root.update_idletasks()
                arrow=app.local_choice._canvas.coords('styled_dropdown_arrow')
                assert len(arrow)==6 and abs(arrow[4]-arrow[0])<=app.local_choice._apply_widget_scaling(9)
                cleanup_choices,cleanup_roots=app.backup_cleanup_choices()
                assert cleanup_choices[0]=='全部项目' and len(cleanup_choices)==3
                assert cleanup_roots[cleanup_choices[1]]==str(first)
                assert cleanup_roots[cleanup_choices[2]]==str(second)
                cleanup_dialog=app.clear_backups_dialog()
                assert cleanup_dialog is not None
                cleanup_dialog.update()
                assert cleanup_dialog.winfo_width()>=560
                action_row=cleanup_dialog.winfo_children()[-1]
                action_buttons=action_row.winfo_children()
                assert len(action_buttons)==2
                assert len({button.winfo_reqheight() for button in action_buttons})==1
                assert all(button.winfo_reqheight()==40 for button in action_buttons)
                cleanup_dialog.destroy(); root.update_idletasks()
                app.client=object()
                app.peer_info={'id':'peer-test','projects':[
                    {'id':'remote-one','name':' Fusion '}, {'id':'remote-two','name':'Fusion'}
                ]}
                app.local_choice.current(0); app.choose_mapping()
                assert app.local()[0]=='local-one' and app.remote()=='remote-two'
                app.local_choice.current(1); app.local_changed()
                assert app.local()[0]=='local-two' and app.remote()=='remote-one'
                app.remote_choice.set(app.remote_choice_labels[1]); app.remote_changed()
                assert app.remote()=='remote-two'
                assert app.config['mappings']['peer-test']['local-two']=='remote-two'
                app.local_choice.current(0); app.local_changed(); assert app.remote()=='remote-two'
                app.local_choice.current(1); app.local_changed(); assert app.remote()=='remote-two'
                app.peer_info={'id':'peer-single','projects':[{'id':'remote-only','name':'Only Project'}]}
                app.choose_mapping()
                assert app.remote_choice.winfo_manager()
                assert app.remote_choice.get()=='Only Project' and app.remote()=='remote-only'
                app.update_progress('walk',12,0,'folder')
                assert app._progress_mode=='indeterminate'
                app.update_progress('files',3,6,'item.txt')
                assert str(app.progress.cget('mode'))=='determinate'
                assert float(app.progress.cget('value'))==50
                app.remote_apply_jobs['diag']={'job_id':'diag','phase':'apply','done':1,'total':4,'path':'item.txt'}
                app.update_peer_apply_progress(app.remote_apply_jobs['diag']); app.update_work_state()
                assert app.progress_box.winfo_manager() and app.next_button.cget('state')=='disabled'
                assert float(app.progress.cget('value'))==25
                app.remote_apply_jobs.clear(); app.update_work_state(); app.progress.stop()
                app.client=None; app.peer_info=None; app.clear_remote_options()
                app.refresh_send_state()
                app.config['projects']={}; app.refresh_projects()
                assert app.send_file_button.winfo_manager() and app.send_file_button.cget('state')=='disabled'
                assert app.send_directory_button.winfo_manager() and app.send_directory_button.cget('state')=='disabled'
                app.client=object(); app.peer_info={'id':'peer-send','name':'发送目标'}; app.refresh_send_state()
                assert app.send_target_text.get()=='已连接 · 发送目标'
                assert app.send_file_button.cget('state')=='normal' and app.send_directory_button.cget('state')=='normal'
                app.client=None; app.peer_info=None; app.refresh_send_state()
                assert app.selection_button.cget('state')=='disabled'
                results.append('Local project switching keeps the selected remote project ID and saved mapping in sync')
                results.append('Scan and apply progress bars switch between indeterminate and measured progress')
                app.plan_dialog(plan,'布局检查','', '完成',lambda:None)
                app.detail_dialog.update()
                assert app.detail_checkbox is not None
                assert len(app.detail_action_buttons)==2
                assert all(button.winfo_height()>=32 for button in app.detail_action_buttons)
                app.detail_dialog.destroy(); app.detail_dialog=None
                sample=next(item for item in plan['actions'] if item['op']=='copy')
                paginated=dict(plan,actions=[dict(sample,path=f'item-{index:04}.txt') for index in range(450)])
                app.plan_dialog(paginated,'分页检查','','完成',lambda:None)
                root.update_idletasks()
                assert len(app.detail_tree.get_children())==200
                app.detail_next_page.invoke(); root.update_idletasks()
                assert app.detail_tree.item(app.detail_tree.get_children()[0],'text')=='item-0200.txt'
                app.detail_next_page.invoke(); root.update_idletasks()
                assert len(app.detail_tree.get_children())==50
                assert app.detail_next_page.cget('state')=='disabled'
                app.detail_dialog.destroy(); app.detail_dialog=None
                results.append('Large change previews page through bounded rows')
                assert root.winfo_reqheight()<=800, f'Layout too tall: {root.winfo_reqheight()}'
                assert app.service is not None
                gui_client=Client('127.0.0.1',gui_port,app.config['code'])
                gui_info=gui_client.info()
                assert gui_info['name']=='隔离诊断' and gui_info['parallel_files']==3
                results.append('Desktop GUI / sync launch page / exclusive page navigation / layout / service startup passed')
            finally:
                if app.service: app.service.close(); app.service=None
                app.close_logger()
        atomic_json(report,{'ok':True,'checks':results})
    except Exception:
        atomic_json(report,{'ok':False,'checks':results,'error':traceback.format_exc()})
    finally:
        if service: service.close()
        if root: root.destroy()
