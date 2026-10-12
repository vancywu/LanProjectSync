"""A small, staged desktop flow inspired by LocalSend's navigation and cards."""
import json
import os
import socket
import threading
import time
import uuid
from pathlib import Path
import tkinter as tk
from tkinter import ttk, messagebox
import customtkinter as ctk
from .gui import Controller, human, STATES, default_config
from .core import SyncError, build_plan, summary
from .network import (Client, PORT, TERMINAL, CONNECTION_TTL, HEARTBEAT_INTERVAL, connection_active,
                      DEFAULT_PARALLEL_FILES, MAX_PARALLEL_FILES, configured_parallel_files)
from .favorites import favorite_identifier, is_favorite
from .project_choices import project_choice_options, project_id_for_choice
from .storage import clear_data_directory, clear_backups

BG='#f6f8f7'; WHITE='#ffffff'; INK='#20312c'; MUTED='#687872'; TEAL='#087f70'
PALE='#e8f3ef'; LINE='#e1e9e5'; FONT='Microsoft YaHei UI'; SIDEBAR='#eef4f1'

def label(parent,text='',size=14,color=INK,bold=False,**kw):
    return ctk.CTkLabel(parent,text=text,text_color=color,font=(FONT,size,'bold' if bold else 'normal'),**kw)

def button(parent,text,command,primary=False,**kw):
    kw.setdefault('height',40)
    kw.setdefault('font',(FONT,13))
    kw.setdefault('corner_radius',10)
    if 'image' in kw: kw.setdefault('compound','left')
    fg_color=kw.pop('fg_color',TEAL if primary else PALE)
    text_color=kw.pop('text_color','white' if primary else INK)
    hover_color=kw.pop('hover_color','#066b5e' if primary else '#dcebe5')
    return ctk.CTkButton(parent,text=text,command=command,
                         fg_color=fg_color,text_color=text_color,hover_color=hover_color,**kw)

class Choice(ctk.CTkComboBox):
    """A themed choice control with the small ttk API used by the controller."""
    def __init__(self,parent,**kw):
        self._choices=list(kw.get('values',()))
        self._selection_handlers=[]
        self._styled_popup=None; self._styled_popup_root=None; self._styled_popup_binding=None
        self._styled_options=[]; self._styled_options_container=None
        style={'command':self._selection_changed,'font':(FONT,13),'dropdown_font':(FONT,13),
               'height':40,'corner_radius':10,'border_width':1,'border_color':LINE,
               'fg_color':WHITE,'text_color':INK,'button_color':'#edf4f0',
               'button_hover_color':PALE,'dropdown_fg_color':WHITE,
               'dropdown_text_color':INK,'dropdown_hover_color':PALE}
        style.update(kw); style['command']=self._selection_changed
        super().__init__(parent,**style)

    def _draw(self,no_color_updates=False):
        super()._draw(no_color_updates)
        if not hasattr(self,'_canvas'): return
        arrows=self._canvas.find_withtag('dropdown_arrow')
        if arrows: self._canvas.delete('dropdown_arrow')
        if not self._canvas.find_withtag('styled_dropdown_arrow'):
            self._canvas.create_line(0,0,0,0,tags=('styled_dropdown_arrow','right_parts'),
                                     capstyle=tk.ROUND,joinstyle=tk.ROUND)
        scale=self._apply_widget_scaling
        center_x=scale(self._current_width-self._current_height/2)
        center_y=scale(self._current_height/2)
        half_width=scale(4); rise=scale(1.5); drop=scale(2.5)
        self._canvas.coords('styled_dropdown_arrow',center_x-half_width,center_y-rise,
                            center_x,center_y+drop,center_x+half_width,center_y-rise)
        color=self._text_color_disabled if self._state==tk.DISABLED else '#536b62'
        self._canvas.itemconfigure('styled_dropdown_arrow',fill=self._apply_appearance_mode(color),
                                   width=max(1,scale(1.4)),capstyle=tk.ROUND,joinstyle=tk.ROUND)
        self._canvas.tag_raise('styled_dropdown_arrow')

    def _open_dropdown_menu(self):
        if self._styled_popup is not None or self._state==tk.DISABLED or not self._values: return
        popup=ctk.CTkToplevel(self.winfo_toplevel())
        popup.withdraw(); popup.overrideredirect(True); popup.attributes('-topmost',True)
        popup.configure(fg_color=BG)
        popup.resizable(False,False)
        self._styled_popup=popup
        popup.bind('<Escape>',lambda event:self._close_styled_popup())

        width=self.winfo_width()
        if width<=1: width=self._apply_widget_scaling(self._desired_width)
        width=min(width,max(220,popup.winfo_screenwidth()-20))
        row_height=42; max_rows=7
        visible_rows=min(len(self._values),max_rows)
        height=visible_rows*row_height+24
        surface=ctk.CTkFrame(popup,fg_color=WHITE,corner_radius=12,border_width=1,border_color=LINE)
        surface.pack(fill='both',expand=True,padx=1,pady=1)
        options=ctk.CTkScrollableFrame(surface,fg_color='transparent',corner_radius=10,
                                       scrollbar_button_color=LINE,
                                       scrollbar_button_hover_color='#b9d0c7')
        options.pack(fill='both',expand=True,padx=5,pady=5)
        options._scrollbar.configure(width=8,corner_radius=4)
        self._styled_options_container=options
        self._styled_options=[]
        for value in self._values:
            selected=value==self.get()
            option=ctk.CTkButton(options,text=value,anchor='w',height=34,
                                 font=(FONT,13),corner_radius=8,border_spacing=12,
                                 fg_color=PALE if selected else 'transparent',
                                 text_color=INK,hover_color='#deebe5',
                                 command=lambda item=value:self._choose_styled_option(item))
            option.pack(fill='x',padx=2,pady=2)
            self._styled_options.append(option)

        x=self.winfo_rootx(); y=self.winfo_rooty()+self.winfo_height()
        screen_width=popup.winfo_screenwidth(); screen_height=popup.winfo_screenheight()
        x=max(8,min(x,screen_width-width-8))
        if y+height>screen_height-8: y=max(8,self.winfo_rooty()-height)
        popup.geometry(f'{width}x{height}+{x}+{y}')
        popup.deiconify(); popup.lift(); popup.focus_force()
        self._styled_popup_root=self.winfo_toplevel()
        self._styled_popup_binding=self._styled_popup_root.bind('<Button-1>',self._close_on_outside_click,add='+')

    def _choose_styled_option(self,value):
        self._close_styled_popup()
        self._dropdown_callback(value)

    def _close_on_outside_click(self,event):
        widget=event.widget
        while widget is not None:
            if widget is self or widget is self._styled_popup: return
            widget=getattr(widget,'master',None)
        self._close_styled_popup()

    def _close_styled_popup(self):
        popup,self._styled_popup=self._styled_popup,None
        if self._styled_popup_root is not None and self._styled_popup_binding:
            try: self._styled_popup_root.unbind('<Button-1>',self._styled_popup_binding)
            except tk.TclError: pass
        self._styled_popup_root=None; self._styled_popup_binding=None
        self._styled_options=[]; self._styled_options_container=None
        if popup is not None:
            try: popup.destroy()
            except tk.TclError: pass

    def _clicked(self,event=None):
        if self._styled_popup is not None: self._close_styled_popup()
        elif self._state!=tk.DISABLED and self._values: self._open_dropdown_menu()

    def configure(self,require_redraw=False,**kw):
        if kw.get('state')==tk.DISABLED: self._close_styled_popup()
        if 'values' in kw:
            self._close_styled_popup(); self._choices=list(kw['values'])
        return super().configure(require_redraw=require_redraw,**kw)

    def destroy(self):
        self._close_styled_popup()
        super().destroy()

    def bind(self,sequence,func,add=None):
        if sequence=='<<ComboboxSelected>>':
            self._selection_handlers.append(func)
            return str(len(self._selection_handlers))
        return super().bind(sequence,func,add)

    def current(self,index=None):
        if index is None:
            try: return self._choices.index(self.get())
            except ValueError: return -1
        if 0<=index<len(self._choices): self.set(self._choices[index])
        elif index<0: self.set('')

    def _selection_changed(self,value):
        for callback in tuple(self._selection_handlers): callback(None)

class Navigation:
    """The controller can update navigation badges without knowing the shell."""
    def __init__(self,app): self.app=app
    def select(self,page): self.app.show_page(page)
    def tabs(self): return tuple(self.app.pages)
    def tab(self,page,**kw):
        if page==self.app.requests:
            count=kw.get('pending',0)
            self.app.nav_buttons[page].configure(text=f'接收  {count}' if count else '接收')

class ModernApp(Controller):
    def __init__(self,*args,**kw):
        self.device_signature=None; self.request_signature=None; self.probe_running=False
        self.peer_banner_generation=0
        self.next_after_scan=None; self.scope_paths=None; self.detail_dialog=None
        self._icon_cache={}; self._device_cache={}; self._favorite_feedback=''
        self._active_page=None; self._work_state_signature=None; self.disconnected_addresses=set(); self.disconnected_sessions={}
        self.remote_choice_labels=[]; self.remote_choice_ids=[]; self.selected_remote_id=None
        super().__init__(*args,**kw)
        self.root.geometry('1120x800'); self.root.minsize(900,660); self.root.configure(bg=BG)
        self.root.after(500,self.refresh_projects_page)
        self.root.after(900,self.probe_saved_devices)
        try:
            import sys
            icon=Path(getattr(sys,'_MEIPASS',Path(__file__).parents[1]))/'app.ico'
            if icon.exists(): self.root.iconbitmap(str(icon))
        except tk.TclError: pass

    def style(self):
        ctk.set_appearance_mode('light'); ctk.set_default_color_theme('green')
        style=ttk.Style(); style.theme_use('clam')
        self.root.option_add('*Font',(FONT,11))
        style.configure('.',font=(FONT,11),background=BG,foreground=INK)
        style.configure('TFrame',background=BG); style.configure('TLabel',background=BG,foreground=INK)
        style.configure('Sub.TLabel',background=BG,foreground=MUTED)
        style.configure('TButton',font=(FONT,11),padding=(12,8),background=PALE,foreground=INK,borderwidth=0)
        style.map('TButton',background=[('active','#dcebe5')],foreground=[('disabled',MUTED)])
        style.configure('Accent.TButton',background=TEAL,foreground='white')
        style.map('Accent.TButton',background=[('active','#066b5e'),('disabled','#a8c9c0')])
        style.configure('TCombobox',font=(FONT,11),fieldbackground=WHITE,foreground=INK,background=WHITE,bordercolor=LINE,lightcolor=LINE,darkcolor=LINE,arrowsize=14,padding=(10,7))
        style.map('TCombobox',fieldbackground=[('readonly',WHITE)],selectbackground=[('readonly',WHITE)],selectforeground=[('readonly',INK)])
        style.configure('Treeview',background=WHITE,fieldbackground=WHITE,foreground=INK,rowheight=34,borderwidth=0,font=(FONT,10))
        style.configure('Treeview.Heading',background=PALE,foreground=INK,font=(FONT,10,'bold'),padding=9,borderwidth=0)
        style.map('Treeview',background=[('selected','#d4ebe3')],foreground=[('selected',INK)])
        style.layout('Treeview',[('Treeview.treearea',{'sticky':'nswe'})])
        style.configure('Vertical.TScrollbar',troughcolor=WHITE,background=PALE,arrowcolor=MUTED,bordercolor=WHITE,darkcolor=WHITE,lightcolor=WHITE)
        style.configure('TProgressbar',background=TEAL,troughcolor=LINE,borderwidth=0)

    def layout(self):
        self.root.grid_rowconfigure(0,weight=1); self.root.grid_columnconfigure(1,weight=1)
        rail=ctk.CTkFrame(self.root,width=188,corner_radius=0,fg_color=SIDEBAR)
        rail.grid(row=0,column=0,sticky='ns'); rail.grid_propagate(False)
        label(rail,'邻同步',25,bold=True).pack(anchor='w',padx=24,pady=(30,30))
        self.content=ctk.CTkFrame(self.root,corner_radius=0,fg_color=BG)
        self.content.grid(row=0,column=1,sticky='nsew'); self.content.grid_rowconfigure(0,weight=1); self.content.grid_columnconfigure(0,weight=1)
        self.workspace=ctk.CTkScrollableFrame(self.content,corner_radius=0,fg_color=BG)
        self.send_page=ctk.CTkScrollableFrame(self.content,corner_radius=0,fg_color=BG)
        self.requests=ctk.CTkScrollableFrame(self.content,corner_radius=0,fg_color=BG)
        self.backups=ctk.CTkFrame(self.content,corner_radius=0,fg_color=BG)
        self.settings=ctk.CTkScrollableFrame(self.content,corner_radius=0,fg_color=BG)
        self.pages=(self.workspace,self.send_page,self.requests,self.backups,self.settings); self.nav_buttons={}
        nav_icons=('folder-sync','send','inbox','history','settings-2')
        for page,title,kind in zip(self.pages,('同步','发送','接收','历史','设置'),nav_icons):
            b=button(rail,title,lambda p=page:self.show_page(p),image=self.icon_image(kind,19),anchor='w',width=156,height=42)
            b.pack(padx=16,pady=4); self.nav_buttons[page]=b
        footer=ctk.CTkFrame(rail,fg_color='transparent'); footer.pack(side='bottom',fill='x',padx=22,pady=24)
        self.service_text=tk.StringVar(value='正在准备…')
        status=ctk.CTkFrame(footer,fg_color='transparent'); status.pack(anchor='w')
        self.ready_dot=ctk.CTkFrame(status,width=8,height=8,corner_radius=4,fg_color=TEAL); self.ready_dot.pack(side='left',padx=(0,8))
        self.ready_label=label(status,'可接收',12,TEAL,bold=True); self.ready_label.pack(side='left')
        self.local_device_name=label(footer,self.config['name'],12,color=MUTED,wraplength=144,justify='left'); self.local_device_name.pack(anchor='w',pady=(10,0))
        self.tabs=Navigation(self)
        self.status=tk.StringVar(value='选择项目和设备，即可开始同步')
        self.workspace_layout(); self.send_layout(); self.requests_layout(); self.backups_layout(); self.settings_layout()
        self.show_page(self.workspace)

    def show_page(self,page):
        # The operation log is a secondary settings dialog, not a home navigation item.
        if page not in self.pages: page=self.workspace
        changed=self._active_page is not page
        for candidate in self.pages:
            if candidate is page:
                if not candidate.grid_info():
                    candidate.grid(row=0,column=0,sticky='nsew')
            elif candidate.grid_info():
                candidate.grid_remove()
        page.tkraise()
        if changed:
            if self._active_page in self.nav_buttons:
                self.nav_buttons[self._active_page].configure(fg_color='transparent')
            self.nav_buttons[page].configure(fg_color=PALE)
            self._active_page=page
        if page==self.backups: self.refresh_backups()

    def header(self,parent,title,subtitle):
        head=ctk.CTkFrame(parent,fg_color='transparent'); head.pack(fill='x',padx=30,pady=(30,22))
        label(head,title,25,bold=True).pack(anchor='w')
        if subtitle: label(head,subtitle,13,MUTED,wraplength=740,justify='left').pack(anchor='w',pady=(6,0))
        return head

    def card(self,parent):
        f=ctk.CTkFrame(parent,fg_color=WHITE,corner_radius=14,border_width=1,border_color=LINE)
        f.pack(fill='x',padx=30,pady=(0,12)); return f

    def icon(self,parent,kind='folder',bg=PALE):
        kind={'folder':'folder-open','device':'laptop-minimal'}.get(kind,kind)
        holder=ctk.CTkFrame(parent,width=48,height=48,fg_color=bg,corner_radius=14)
        holder.grid_propagate(False); holder.pack_propagate(False)
        label(holder,image=self.icon_image(kind,23),text='').place(relx=.5,rely=.5,anchor='center')
        return holder

    def icon_image(self,kind,size=20):
        key=(kind,size)
        if key not in self._icon_cache:
            from PIL import Image
            path=Path(__file__).parent/'assets'/'lucide'/f'{kind}.png'
            self._icon_cache[key]=ctk.CTkImage(light_image=Image.open(path).convert('RGBA'),
                                               dark_image=Image.open(path).convert('RGBA'),size=(size,size))
        return self._icon_cache[key]

    def tree(self,parent,columns,titles,height=10):
        frame=ctk.CTkFrame(parent,fg_color=WHITE,corner_radius=12,border_width=1,border_color=LINE)
        frame.pack(fill='both',expand=True)
        tree=ttk.Treeview(frame,columns=columns,selectmode='extended',height=height,style='Treeview')
        tree.heading('#0',text='路径 / 项目'); tree.column('#0',width=420,minwidth=120,stretch=True)
        for column,title in zip(columns,titles):
            tree.heading(column,text=title); tree.column(column,width=130,minwidth=70,stretch=False)
        scroll=ctk.CTkScrollbar(frame,orientation='vertical',command=tree.yview,width=12,
                                fg_color=WHITE,button_color=LINE,button_hover_color='#b9d0c7')
        tree.configure(yscrollcommand=scroll.set)
        frame.grid_rowconfigure(0,weight=1); frame.grid_columnconfigure(0,weight=1)
        tree.grid(row=0,column=0,sticky='nsew',padx=(1,0),pady=1)
        scroll.grid(row=0,column=1,sticky='ns',padx=(0,2),pady=2)
        return tree

    def workspace_layout(self):
        self.header(self.workspace,'同步','')
        project=self.card(self.workspace)
        top=ctk.CTkFrame(project,fg_color='transparent'); top.pack(fill='x',padx=20,pady=(18,14))
        self.icon(top,'folder').pack(side='left',padx=(0,14))
        info=ctk.CTkFrame(top,fg_color='transparent'); info.pack(side='left',fill='x',expand=True)
        label(info,'本机项目',11,MUTED).pack(anchor='w',pady=(0,2))
        self.local_static=label(info,'添加一个项目文件夹',15,bold=True); self.local_static.pack(anchor='w',pady=(0,2))
        self.local_choice=Choice(info,state='readonly',values=[])
        self.local_choice.pack(anchor='w',fill='x'); self.local_choice.bind('<<ComboboxSelected>>',self.local_changed)
        button(top,'添加项目',self.add_project,image=self.icon_image('folder-plus',17),width=118,height=36).pack(side='right',padx=(12,0))
        self.scope_text=tk.StringVar(value='整个项目')
        scopebar=ctk.CTkFrame(project,fg_color='transparent'); scopebar.pack(fill='x',padx=20,pady=(0,16))
        self.scope_label=label(scopebar,size=12,color=MUTED,textvariable=self.scope_text); self.scope_label.pack(side='left')
        self.selection_button=button(scopebar,'选择文件',self.open_selection,image=self.icon_image('search',16),width=110,height=32)
        self.selection_button.pack(side='right')
        self.address=tk.StringVar(value=(self.config.get('peers') or [''])[0])
        # Keep address parsing/controller behavior; the editable field lives in a dialog.
        hidden=ttk.Frame(self.root); self.address_box=ttk.Combobox(hidden,textvariable=self.address)
        file_tree_host=ctk.CTkFrame(self.root,fg_color='transparent')
        self.files=self.tree(file_tree_host,('local','remote','action'),('本地','对端','差异'),height=6)
        nearby=ctk.CTkFrame(self.workspace,fg_color='transparent'); nearby.pack(fill='x',padx=30,pady=(6,10))
        label(nearby,'附近设备',16,bold=True).pack(side='left')
        button(nearby,'连接设备',self.manual_connect,image=self.icon_image('link',15),width=110,height=32).pack(side='right')
        button(nearby,'刷新',self.refresh_nearby,image=self.icon_image('refresh-cw',14),width=76,height=32).pack(side='right',padx=8)
        self.device_area=ctk.CTkFrame(self.workspace,fg_color='transparent'); self.device_area.pack(fill='x',padx=30)
        self.peer_text=tk.StringVar(value='选择一台设备')
        self.target_box=self.card(self.workspace)
        target=ctk.CTkFrame(self.target_box,fg_color='transparent'); target.pack(fill='x',padx=20,pady=12)
        label(target,'另一台设备的项目',13,color=MUTED).pack(side='left',padx=(0,14))
        self.remote_name=label(target,'',14,bold=True,anchor='w')
        self.remote_choice=Choice(target,state='readonly',values=[]); self.remote_choice.bind('<<ComboboxSelected>>',self.remote_changed)
        self.target_box.pack_forget()
        self.direction=tk.StringVar(value='push'); self.mirror=tk.BooleanVar(value=False)
        modes=ctk.CTkFrame(self.workspace,fg_color='transparent'); modes.pack(fill='x',padx=30,pady=(10,14))
        self.direction_buttons={}
        direction_group=ctk.CTkFrame(modes,fg_color=WHITE,corner_radius=11,border_width=1,border_color=LINE)
        direction_group.pack(side='left')
        for value,title in (('push','发送到另一台'),('pull','从另一台取回')):
            item=button(direction_group,title,lambda v=value:self.set_direction(v),width=150,height=36,corner_radius=9)
            item.pack(side='left',padx=2,pady=2); self.direction_buttons[value]=item
        button(modes,'选项',self.sync_options,image=self.icon_image('more-horizontal',16),width=84,height=34).pack(side='right')
        self.next_button=button(self.workspace,'检查并同步',self.next_step,primary=True,height=46)
        self.next_button.pack(fill='x',padx=30,pady=(0,14))
        self.primary_hint=tk.StringVar(value='')
        self.primary_hint_label=label(self.workspace,size=12,color=MUTED,textvariable=self.primary_hint,wraplength=680,justify='center')
        self.set_direction('push')
        self.progress_box=ctk.CTkFrame(self.content,fg_color=WHITE,corner_radius=14,border_width=1,border_color=LINE)
        self.progress=ttk.Progressbar(self.progress_box,maximum=100); self.progress.pack(fill='x',padx=18,pady=(18,8))
        self.progress_text=tk.StringVar(value='准备就绪')
        label(self.progress_box,size=12,color=MUTED,textvariable=self.progress_text,wraplength=640,justify='left').pack(anchor='w',padx=18,pady=(0,10))
        label(self.progress_box,size=12,textvariable=self.status,wraplength=640,justify='left').pack(anchor='w',padx=18,pady=(0,12))
        button(self.progress_box,'取消',self.cancel_current,width=80,height=30).pack(anchor='e',padx=18,pady=(0,14))
        self.refresh_devices()

    def send_layout(self):
        self.header(self.send_page,'发送','')
        target=self.card(self.send_page)
        row=ctk.CTkFrame(target,fg_color='transparent'); row.pack(fill='x',padx=20,pady=16)
        self.icon(row,'device').pack(side='left',padx=(0,14))
        details=ctk.CTkFrame(row,fg_color='transparent'); details.pack(side='left',fill='x',expand=True)
        label(details,'发送到',11,MUTED).pack(anchor='w',pady=(0,3))
        self.send_target_text=tk.StringVar(value='尚未连接设备')
        label(details,size=15,bold=True,textvariable=self.send_target_text).pack(anchor='w')
        self.send_connect_button=button(row,'连接设备',self.manual_connect,image=self.icon_image('link',15),width=112,height=36)
        self.send_connect_button.pack(side='right')
        actions=ctk.CTkFrame(self.send_page,fg_color='transparent')
        actions.pack(fill='x',padx=30,pady=(10,0))
        actions.grid_columnconfigure((0,1),weight=1,uniform='send-actions')
        self.send_file_button=self._send_action(actions,0,'发送文件','选择一个文件，对端批准后保存','file-text',self.send_single_file)
        self.send_directory_button=self._send_action(actions,1,'发送目录','发送整个文件夹及其中的内容','folder-open',self.send_directory)
        self.refresh_send_state()

    def _send_action(self,parent,column,title,description,icon,command):
        card=ctk.CTkFrame(parent,fg_color=WHITE,corner_radius=14,border_width=1,border_color=LINE)
        card.grid(row=0,column=column,sticky='nsew',padx=(0,8) if column==0 else (8,0))
        self.icon(card,icon).pack(anchor='w',padx=20,pady=(20,12))
        label(card,title,17,bold=True).pack(anchor='w',padx=20)
        label(card,description,12,MUTED,wraplength=350,justify='left').pack(anchor='w',padx=20,pady=(6,18))
        action=button(card,title,command,primary=True,image=self.icon_image('send',15),height=40)
        action.pack(fill='x',padx=20,pady=(0,20))
        return action

    def refresh_send_state(self):
        if not hasattr(self,'send_file_button'): return
        connected=bool(self.client and self.peer_info)
        self.send_target_text.set(f'已连接 · {self.peer_info.get("name","另一台设备")}' if connected else '尚未连接设备')
        state='normal' if connected and not self.busy else 'disabled'
        self.send_file_button.configure(state=state); self.send_directory_button.configure(state=state)
        self.send_connect_button.configure(state='disabled' if self.busy else 'normal')

    def set_direction(self,value):
        if self.busy: return
        self.direction.set(value)
        for key,item in self.direction_buttons.items():
            active=key==value
            item.configure(fg_color=TEAL if active else 'transparent',
                           text_color='white' if active else INK,
                           hover_color='#066b5e' if active else PALE)
        self.set_hint('')
        self.render_files()

    def set_hint(self,text):
        self.primary_hint.set(text)
        if text and not self.primary_hint_label.winfo_manager(): self.primary_hint_label.pack(pady=(0,10))
        if not text: self.primary_hint_label.pack_forget()

    def clear_remote_options(self):
        self.remote_ids=[]; self.remote_choice_labels=[]; self.remote_choice_ids=[]; self.selected_remote_id=None
        if hasattr(self,'remote_choice'):
            self.remote_choice.set(''); self.remote_choice.configure(values=[])

    def local_changed(self,event=None):
        self.scope_paths=None; self.scope_text.set('整个项目'); self.invalidate(); self.update_project_info(); self.choose_mapping()

    def remote_changed(self,event=None):
        self.scope_paths=None; self.scope_text.set('整个项目'); self.invalidate()
        if not self.client or not self.peer_info: return
        selected=project_id_for_choice(self.remote_choice.get(),self.remote_choice_labels,self.remote_choice_ids)
        self.selected_remote_id=selected
        if selected:
            try: pid,_=self.local()
            except SyncError: return
            mappings=self.config.setdefault('mappings',{}).setdefault(self.peer_info['id'],{})
            if mappings.get(pid)!=selected:
                mappings[pid]=selected; self.save()

    def refresh_projects(self):
        selected=self.local_choice.current() if hasattr(self,'local_choice') else -1
        super().refresh_projects()
        projects=[dict(self.config['projects'][pid],id=pid) for pid in self.local_ids]
        values,_=project_choice_options(projects)
        self.local_choice.configure(values=values)
        if self.local_ids: self.local_choice.current(max(0,min(selected,len(self.local_ids)-1)))
        self.update_project_info()
        if self.peer_info: self.choose_mapping()
        if hasattr(self,'projects_area'): self.refresh_projects_page()

    def local(self):
        if not self.local_ids:
            raise SyncError('尚未添加本机项目，请点击“添加项目”')
        if len(self.local_ids)==1:
            pid=self.local_ids[0]
        else:
            index=self.local_choice.current()
            if index<0 or index>=len(self.local_ids):
                raise SyncError('请选择要同步的本机项目')
            pid=self.local_ids[index]
        project=self.config.get('projects',{}).get(pid)
        if project is None:
            raise SyncError('这个本机项目已移除，请重新选择')
        return pid,project

    def remote(self):
        if not self.client or not self.peer_info:
            raise SyncError('请先连接另一台设备')
        if not self.remote_choice_ids:
            raise SyncError('对端尚未添加项目，请先添加')
        selected=project_id_for_choice(self.remote_choice.get(),self.remote_choice_labels,self.remote_choice_ids)
        if selected is None:
            raise SyncError('请选择要同步的对端项目')
        self.selected_remote_id=selected
        return selected

    def add_project(self):
        previous=set(self.config['projects'])
        super().add_project()
        added=[pid for pid in self.local_ids if pid not in previous]
        if added:
            self.local_choice.current(self.local_ids.index(added[0])); self.local_changed()
            self.refresh_projects_page()

    def ask_project_name(self,initialvalue):
        win=self.dialog('项目名称',420,220)
        label(win,'项目名称',21,bold=True).pack(anchor='w',padx=26,pady=(24,8))
        value=tk.StringVar(value=initialvalue)
        entry=ctk.CTkEntry(win,textvariable=value,height=40,font=(FONT,13)); entry.pack(fill='x',padx=26)
        row=ctk.CTkFrame(win,fg_color='transparent'); row.pack(fill='x',padx=26,pady=20)
        def accept():
            if not value.get().strip():
                messagebox.showinfo('项目名称','请输入名称',parent=win); return
            win.destroy()
        button(row,'取消',win.destroy,width=84).pack(side='right',padx=(8,0))
        button(row,'添加',accept,primary=True,width=84).pack(side='right')
        entry.focus_set(); win.wait_window()
        return value.get().strip()

    def update_project_info(self):
        if not hasattr(self,'local_static'): return
        if not self.local_ids:
            self.local_static.configure(text='添加一个项目文件夹')
            self.local_choice.pack_forget()
            self.scope_text.set('')
            self.selection_button.configure(state='disabled')
            return
        self.scope_text.set('整个项目')
        self.selection_button.configure(state='normal')
        try: _,p=self.local()
        except SyncError: return
        if len(self.local_ids)==1:
            self.local_static.configure(text=p['name'])
            self.local_choice.pack_forget()
        else:
            self.local_static.configure(text='选择项目')
            self.local_choice.pack(anchor='w',fill='x')

    def choose_mapping(self):
        if not self.peer_info: return
        remotes=self.peer_info.get('projects',[])
        self.remote_choice_labels,self.remote_choice_ids=project_choice_options(remotes)
        self.remote_ids=list(self.remote_choice_ids)
        self.remote_choice.configure(values=self.remote_choice_labels)
        if not remotes:
            self.selected_remote_id=None
            self.remote_choice.set('')
            self.remote_choice.pack_forget(); self.remote_name.configure(text='对端尚未添加项目')
            self.remote_name.pack(side='left',fill='x',expand=True,anchor='w')
            return
        self.remote_name.pack_forget()
        try: pid,p=self.local()
        except SyncError:
            self.selected_remote_id=None
            self.remote_choice.set('')
            if not self.remote_choice.winfo_manager():
                self.remote_choice.pack(side='left',fill='x',expand=True)
            return
        saved=self.config.get('mappings',{}).get(self.peer_info['id'],{}).get(pid)
        selected=saved if saved in self.remote_choice_ids else None
        if selected is None:
            local_name=str(p.get('name','')).strip().casefold()
            matching=[x['id'] for x in remotes if str(x.get('name','')).strip().casefold()==local_name]
            if len(matching)==1: selected=matching[0]
        if selected is None and len(self.remote_choice_ids)==1: selected=self.remote_choice_ids[0]
        self.selected_remote_id=selected
        if selected is not None:
            display=self.remote_choice_labels[self.remote_choice_ids.index(selected)]
            self.remote_choice.set(display)
            mappings=self.config.setdefault('mappings',{}).setdefault(self.peer_info['id'],{})
            if mappings.get(pid)!=selected:
                mappings[pid]=selected; self.save()
        else:
            self.remote_choice.set('')
        if not self.remote_choice.winfo_manager(): self.remote_choice.pack(side='left',fill='x',expand=True)

    def connected_visual(self):
        if self.client and self.peer_info:
            self.target_box.pack(after=self.device_area,fill='x',padx=30,pady=(10,0))
            connection=(self.client,self.peer_info['id'])
            if connection!=getattr(self,'visual_connection',None):
                self.choose_mapping(); self.visual_connection=connection
            self.config.setdefault('device_names',{})[self.address.get()]=self.peer_info['name']
            self.config.setdefault('device_trust',{})[self.address.get()]=True
            self.config.setdefault('device_ids',{})[self.address.get()]=self.peer_info['id']
            self.config.setdefault('known_connections',{})[self.address.get()]={'id':self.peer_info['id'],'at':time.time()}
            self.save()
        else: self.target_box.pack_forget(); self.visual_connection=None
        self.refresh_send_state()
        self.device_signature=None; self.refresh_devices()

    def connect(self):
        if self.busy: return
        # A failed new connection must not leave the old selected device active.
        if self.client and self.connection_target:
            self.disconnected_addresses.add(f'{self.connection_target[0]}:{self.connection_target[1]}')
            self.disconnect_active_connection()
        self.client=None; self.peer_info=None; self.clear_remote_options(); self.target_box.pack_forget(); self.visual_connection=None
        self.refresh_send_state()
        self.scope_paths=None; self.scope_text.set('整个项目')
        self.invalidate()
        super().connect()

    def work(self,description,fn,callback=None):
        def completed(value):
            if callback: callback(value)
            self.connected_visual(); self.refresh_projects_page(); self.update_work_state()
        def run():
            try: return fn()
            except Exception:
                self.next_after_scan=None
                raise
        started=super().work(description,run,completed)
        self.update_work_state(); return started

    def update_work_state(self):
        if not hasattr(self,'next_button'): return
        remote_apply=bool(self.remote_apply_jobs)
        remote_scan=bool(self.remote_scan_jobs) or bool(getattr(self,'remote_stage_jobs',{}))
        processing=self.busy or bool(self.active_job) or remote_apply or remote_scan
        signature=(self.busy,bool(self.active_job),remote_apply,remote_scan)
        if signature==self._work_state_signature: return
        self._work_state_signature=signature
        self.next_button.configure(state='disabled' if processing else 'normal')
        self.local_choice.configure(state='disabled' if processing else 'readonly')
        self.remote_choice.configure(state='disabled' if processing else 'readonly')
        for item in self.direction_buttons.values(): item.configure(state='disabled' if processing else 'normal')
        self.refresh_send_state()
        if processing:
            self.progress_box.grid(row=1,column=0,sticky='ew',padx=30,pady=(0,16))
            self.next_button.configure(text='正在写入' if remote_apply and not self.busy else '正在处理')
        else:
            self.next_button.configure(text='检查并同步')
            self.progress_box.grid_remove()

    def pump(self):
        super().pump(); self.update_work_state()

    def refresh_devices(self):
        if not hasattr(self,'device_area'): return
        devices={}; known=set(self.config.get('peers',[])); now=time.time()
        if self.service:
            with self.service.lock:
                discovered=[dict(d) for d in self.service.discovered.values()]
            for d in discovered:
                address=f'{d["host"]}:{d["port"]}'
                age=now-d.get('seen',0); online=0<=age<CONNECTION_TTL
                if online or address in known or address in self.disconnected_addresses:
                    active=connection_active(d,now) and address not in self.disconnected_addresses
                    prior=self.config.get('known_connections',{})
                    had_connection=address in prior or bool(d.get('last_connection_at') or d.get('connected_at')) or address in self.disconnected_addresses
                    if not had_connection and d.get('id'):
                        had_connection=any(isinstance(v,dict) and v.get('id')==d['id'] for v in prior.values())
                    devices[address]=dict(d,online=online,connection_active=active,
                        recent_connection=now-d.get('connected_at',0)<15,
                        had_connection=had_connection)
        names=self.config.get('device_names',{})
        for addr in self.config.get('peers',[]):
            devices.setdefault(addr,{'name':names.get(addr,'常用设备'),'online':False,'verified':self.config.get('device_trust',{}).get(addr,True),
                                     'had_connection':addr in self.config.get('known_connections',{}) or addr in self.disconnected_addresses})
        if self.client and self.peer_info:
            devices[self.address.get()]={'id':self.peer_info['id'],'name':self.peer_info['name'],'online':True,
                                         'verified':True,'connection_active':True,'had_connection':True}
        self._device_cache=devices
        favorites=self.config.get('favorites',[]); known_ids=self.config.get('device_ids',{})
        order=sorted(devices,key=lambda a:(not is_favorite(favorites,a,devices[a],known_ids),not devices[a]['online'],devices[a]['name']))
        signature=tuple((a,devices[a]['name'],devices[a]['online'],devices[a].get('verified',False),
                         devices[a].get('connection_active',False),devices[a].get('had_connection',False),
                         is_favorite(favorites,a,devices[a],known_ids),
                         self.client is not None and a==self.address.get()) for a in order)
        if signature==self.device_signature: return
        self.device_signature=signature
        for child in self.device_area.winfo_children(): child.destroy()
        self.address_box.configure(values=order)
        if not order:
            empty=ctk.CTkFrame(self.device_area,fg_color=PALE,corner_radius=14)
            empty.pack(fill='x',pady=(0,10))
            label(empty,'正在寻找设备',14,color=MUTED).pack(pady=18)
        for addr in order[:6]:
            d=devices[addr]; selected=self.client is not None and addr==self.address.get()
            connected=selected or d.get('connection_active',False)
            favorite=is_favorite(favorites,addr,d,known_ids)
            card=ctk.CTkFrame(self.device_area,fg_color=WHITE,corner_radius=14,border_width=2 if connected else 1,border_color=TEAL if connected else LINE)
            card.pack(fill='x',pady=(0,8))
            row=ctk.CTkFrame(card,fg_color='transparent'); row.pack(fill='x',padx=16,pady=12)
            self.icon(row,'device').pack(side='left',padx=(0,14))
            text=ctk.CTkFrame(row,fg_color='transparent'); text.pack(side='left',fill='x',expand=True)
            label(text,d['name'],15,bold=True).pack(anchor='w')
            info='已连接到本机' if connected and not selected else '已连接' if selected else '连接已断开' if d.get('had_connection') else '可连接' if d['online'] and d.get('verified') else '首次连接需配对' if d['online'] else '上次使用的设备'
            label(text,info,12,color=TEAL if d['online'] else MUTED).pack(anchor='w',pady=(3,0))
            button(row,'已收藏' if favorite else '收藏',lambda a=addr:self.toggle_favorite(a),image=self.icon_image('star',16),
                   fg_color=PALE if favorite else '#f3f6f5',text_color=TEAL if favorite else MUTED,
                   width=88,height=34,font=(FONT,11)).pack(side='right',padx=(10,0))
            button(row,'断开' if selected else '已连接' if connected else '连接',
                   lambda a=addr,x=d,s=selected,c=connected:self.device_action(a,x,s,c),
                   primary=connected,width=82,height=36,state='normal').pack(side='right')

    def toggle_favorite(self,addr):
        favorites=self.config.setdefault('favorites',[])
        device=self._device_cache.get(addr,{})
        key=favorite_identifier(addr,device)
        known_ids=self.config.setdefault('device_ids',{})
        was_favorite=is_favorite(favorites,addr,device,known_ids)
        if was_favorite:
            remove={addr,key}
            if device.get('id'):
                remove.update(saved for saved,old_id in known_ids.items() if old_id==device['id'])
            self.config['favorites']=[x for x in favorites if x not in remove]
        else:
            favorites.append(key)
            if addr not in self.config['peers']: self.config['peers'].append(addr)
        if device.get('name'): self.config.setdefault('device_names',{})[addr]=device['name']
        if device.get('id'): self.config.setdefault('device_ids',{})[addr]=device['id']
        if 'verified' in device: self.config.setdefault('device_trust',{})[addr]=device['verified']
        self.save(); self.device_signature=None; self.refresh_devices()
        message='已取消收藏' if was_favorite else '已收藏到常用设备'
        self.status.set(f'{device.get("name","设备")} {message}')
        self.primary_hint.set(message)

    def device_action(self,addr,device,selected,connected):
        if selected:
            self.disconnected_addresses.add(addr)
            self.disconnect_active_connection()
            self.client=None; self.peer_info=None; self.clear_remote_options()
            self.peer_text.set('未连接'); self.target_box.pack_forget(); self.visual_connection=None
            self.refresh_send_state()
            self.invalidate(); self.device_signature=None; self.refresh_devices()
            self.status.set(f'已断开与{device.get("name","设备")}的连接')
        elif connected:
            self.select_device(addr,device)
        else: self.select_device(addr,device)

    def select_device(self,addr,device):
        if self.busy: return
        if self.client and self.peer_info and addr==self.address.get() and self.peer_info.get('id')==device.get('id'):
            return
        self.address.set(addr)
        if not device.get('verified'):
            self.pair_dialog(addr,device['name']); return
        self.connect()

    def refresh_nearby(self):
        self.device_signature=None; self.refresh_devices(); self.probe_saved_devices()

    def probe_saved_devices(self):
        if self.probe_running or self.busy or not self.service: return
        addresses=list(dict.fromkeys(self.config.get('peers',[])))[:12]
        if not addresses: return
        self.probe_running=True; code=self.config['code']; service=self.service
        def probe():
            try:
                for addr in addresses:
                    host,sep,port=addr.partition(':')
                    try:
                        c=Client(host,int(port) if sep else PORT,code)
                        identity={'id':self.config['id'],'name':self.config['name'],'port':service.port,'announce':False}
                        info=c.info(identity)
                        with service.lock:
                            previous=service.discovered.get(info['id'],{})
                            service.discovered[info['id']]=dict(previous,id=info['id'],name=info['name'],host=host,
                                port=c.port,seen=time.time(),verified=True)
                        self.events.put(('network','device',None))
                    except Exception: pass
            finally: self.probe_running=False
        threading.Thread(target=probe,daemon=True).start()

    def peer_connected(self,peer):
        address=f'{peer["host"]}:{peer["port"]}'
        if peer.get('session') and peer['session'] != getattr(self,'disconnected_sessions',{}).get(address):
            self.disconnected_addresses.discard(address)
            getattr(self,'disconnected_sessions',{}).pop(address,None)
        self.config['peers']=list(dict.fromkeys([address]+self.config.get('peers',[])))[:12]
        self.config.setdefault('device_names',{})[address]=peer['name']
        self.config.setdefault('device_trust',{})[address]=True
        self.config.setdefault('device_ids',{})[address]=peer['id']
        self.config.setdefault('known_connections',{})[address]={'id':peer['id'],'at':time.time()}
        self.save(); self.device_signature=None; self.refresh_devices()
        self.peer_banner_text.set(f'{peer["name"]} 已连接到本机')
        self.peer_banner_generation+=1; generation=self.peer_banner_generation
        self.peer_banner.place(relx=.5,rely=1.0,anchor='s',y=-18,relwidth=.90)
        self.peer_banner.lift()
        self.root.after(5000,lambda:self.hide_peer_banner(generation))
        self.pending_reverse_peer=dict(peer)
        self.ensure_reverse_connection()

    def ensure_reverse_connection(self):
        peer=getattr(self,'pending_reverse_peer',None)
        if not peer or self.client or self.busy or self.active_job or not self.service or getattr(self,'reverse_probe_running',False): return
        self.pending_reverse_peer=None; self.reverse_probe_running=True
        service=self.service; code=self.config['code']
        session=peer.get('session') or uuid.uuid4().hex
        def probe():
            client=Client(peer['host'],peer['port'],code)
            try:
                info=client.info(timeout=10)
                if info.get('id') != peer['id'] or info['id']==self.config['id']: raise SyncError('设备身份不匹配')
                self.events.put(('network','reverse-connected',(peer,client,info,session,service)))
            except Exception:
                self.events.put(('network','reverse-connected',(peer,None,None,session,service)))
        threading.Thread(target=probe,daemon=True).start()

    def reverse_connected(self,peer,client,info,session,service):
        self.reverse_probe_running=False
        if service is not self.service or not client or self.client: return
        address=f'{peer["host"]}:{peer["port"]}'
        if address in self.disconnected_addresses: return
        if self.busy or self.active_job:
            self.pending_reverse_peer=peer; return
        with service.lock:
            record=service.discovered.get(peer['id'],{})
            if not connection_active(record) or record.get('connection_session') != session: return
        self.address.set(address); self.client=client; self.peer_info=info
        self.connection_started_at=time.time()
        self.connection_session=session; self.connection_target=(peer['host'],peer['port'])
        self.connection_last_seen=time.monotonic(); self.connection_last_ping=0
        self.connection_ping_running=False; self.connection_ping_failures=0
        self.peer_text.set(f'已连接 · {info["name"]}')
        self.clear_remote_options(); self.invalidate(); self.connected_visual(); self.update_work_state()

    def peer_disconnected(self,peer):
        if peer.get('at',float('inf')) < getattr(self,'connection_started_at',0): return
        if self.peer_info and self.peer_info.get('id')==peer.get('id'):
            with self.service.lock:
                if connection_active(self.service.discovered.get(peer['id'],{})): return
            self.connection_last_seen=0
            self.peer_heartbeat_result(self.connection_session,False)

    def remember_connected_peer(self,address,info):
        self.connection_started_at=time.time()
        self.disconnected_addresses.discard(address)
        getattr(self,'disconnected_sessions',{}).pop(address,None)
        self.config.setdefault('known_connections',{})[address]={'id':info['id'],'at':time.time()}
        self.config.setdefault('device_ids',{})[address]=info['id']
        self.save()

    def hide_peer_banner(self,generation=None):
        if generation is not None and generation!=self.peer_banner_generation: return
        if hasattr(self,'peer_banner'): self.peer_banner.place_forget()

    def periodic(self):
        super().periodic()
        self.ensure_reverse_connection()
        self.maintain_connection()
        if time.time()-getattr(self,'last_probe',0)>10:
            self.last_probe=time.time(); self.probe_saved_devices()

    def maintain_connection(self):
        if not (self.client and self.peer_info and self.connection_session and self.connection_target): return
        if self.connection_ping_running or time.monotonic()-getattr(self,'connection_last_ping',0)<HEARTBEAT_INTERVAL: return
        host,port=self.connection_target; session=self.connection_session
        fingerprint=self.client.fingerprint; code=self.config['code']; service=self.service
        identity={'id':self.config['id'],'name':self.config['name'],
                  'port':service.port if service else self.config['port'],
                  'announce':False,'session':session,'connected':True}
        self.connection_ping_running=True; self.connection_last_ping=time.monotonic()
        def ping():
            ok=True; error=''
            try:
                client=Client(host,port,code); client.fingerprint=fingerprint
                client.call('GET','/info',obj=identity,timeout=3)
            except Exception as exc: ok=False; error=str(exc)
            self.events.put(('peer-heartbeat',session,ok,error))
        threading.Thread(target=ping,daemon=True).start()

    def peer_heartbeat_result(self,session,ok,error=''):
        if session!=self.connection_session: return
        self.connection_ping_running=False
        if ok:
            self.connection_last_seen=time.monotonic(); self.connection_ping_failures=0
            return
        self.connection_ping_failures+=1
        if time.monotonic()-self.connection_last_seen<CONNECTION_TTL: return
        name=self.peer_info['name'] if self.peer_info else '设备'
        address=f'{self.connection_target[0]}:{self.connection_target[1]}' if self.connection_target else self.address.get()
        self.disconnected_addresses.add(address)
        self.disconnect_active_connection(notify_peer=False)
        self.client=None; self.peer_info=None; self.clear_remote_options()
        self.peer_text.set('连接已断开'); self.target_box.pack_forget(); self.visual_connection=None
        self.refresh_send_state()
        self.invalidate(); self.device_signature=None; self.refresh_devices()
        message=f'与{name}的连接已断开'
        self.status.set(message); self.primary_hint.set(message)

    def dialog(self,title,w=600,h=360):
        win=ctk.CTkToplevel(self.root); win.title(title); win.geometry(f'{w}x{h}'); win.minsize(w,h)
        win.configure(fg_color=BG); win.transient(self.root); win.after(60,win.grab_set)
        return win

    def manual_connect(self):
        win=self.dialog('连接设备',520,260)
        label(win,'连接设备',22,bold=True).pack(anchor='w',padx=26,pady=(24,8))
        label(win,'输入另一台设备的 IP 地址',12,MUTED).pack(anchor='w',padx=26,pady=(0,14))
        entry=ctk.CTkEntry(win,textvariable=self.address,height=40,width=460,font=(FONT,13)); entry.pack(fill='x',padx=26)
        row=ctk.CTkFrame(win,fg_color='transparent'); row.pack(fill='x',padx=26,pady=20)
        button(row,'连接',lambda:(win.destroy(),self.connect()),primary=True).pack(side='right')
        button(row,'配对设备',lambda:(win.destroy(),self.pair_dialog(self.address.get(),'另一台设备'))).pack(side='left')

    def pair_dialog(self,address='',name='另一台设备'):
        if self.busy: return
        self.port_var.set(str(self.config['port']))
        if self.service and any(j['state'] not in TERMINAL for j in self.service.jobs.values()):
            messagebox.showinfo('尚有任务','请先完成或取消当前任务'); return
        win=self.dialog('配对设备',600,340)
        label(win,'输入另一台设备的配对码',22,bold=True).pack(anchor='w',padx=28,pady=(24,8))
        label(win,'从对端“接收”页复制配对码',12,MUTED).pack(anchor='w',padx=28,pady=(0,18))
        value=tk.StringVar()
        entry=ctk.CTkEntry(win,textvariable=value,height=42,placeholder_text='粘贴配对码',width=540,font=(FONT,13)); entry.pack(fill='x',padx=28)
        result=tk.StringVar(value='')
        label(win,size=12,color='#b44f46',textvariable=result).pack(anchor='w',padx=28,pady=(8,0))
        row=ctk.CTkFrame(win,fg_color='transparent'); row.pack(fill='x',padx=28,pady=16)
        def save():
            code=value.get().strip()
            if len(code)<16 or len(code)>128: result.set('配对码长度不正确'); return
            self.code_var.set(code); self.apply_settings()
            if self.config['code']!=code or not self.service:
                result.set('设置未生效，请重试'); return
            win.destroy()
            if address: self.address.set(address); self.root.after(200,self.connect)
        button(row,'配对并连接' if address else '完成配对',save,primary=True).pack(side='right')
        button(row,'取消',win.destroy,width=90).pack(side='right',padx=10)

    def sync_options(self):
        if self.busy: return
        win=self.dialog('同步选项',540,280)
        label(win,'同步选项',22,bold=True).pack(anchor='w',padx=26,pady=(24,12))
        ctk.CTkSwitch(win,text='删除目标端多出的文件',variable=self.mirror,font=(FONT,13),
                      progress_color=TEAL,command=self.render_files).pack(anchor='w',padx=26,pady=8)
        label(win,'删除前会显示清单，并需对端批准',12,MUTED).pack(anchor='w',padx=26,pady=(4,16))
        button(win,'完成',lambda:(self.set_hint('删除内容会列入清单' if self.mirror.get() else ''),win.destroy()),primary=True,width=94).pack(anchor='e',padx=26,pady=(0,20))

    def require_sync_selection(self):
        for resolve in (self.local,self.remote):
            try: resolve()
            except SyncError as error:
                self.set_hint(str(error)); return False
        return True

    def next_step(self):
        if not self.require_sync_selection(): return
        self.set_hint('')
        self.next_after_scan=lambda:self.preview(self.scope_paths is None)
        self.compare()
        if not self.busy: self.next_after_scan=None

    def render_files(self):
        super().render_files()
        if self.scope_paths:
            self.files.selection_set([p for p in self.scope_paths if self.files.exists(p)])
        if self.next_after_scan and not self.busy:
            callback=self.next_after_scan; self.next_after_scan=None; self.root.after_idle(callback)

    def open_selection(self):
        if self.busy: return
        if not self.require_sync_selection(): return
        self.next_after_scan=self.selection_dialog; self.compare()
        if not self.busy: self.next_after_scan=None

    def selection_dialog(self):
        win=self.dialog('选择部分文件',820,580)
        label(win,'选择要同步的内容',24,bold=True).pack(anchor='w',padx=26,pady=(22,4))
        label(win,'文件夹包含子项，按住 Ctrl 可多选',12,MUTED).pack(anchor='w',padx=26,pady=(0,12))
        box=ctk.CTkFrame(win,fg_color='transparent'); box.pack(fill='both',expand=True,padx=26)
        tree=self.tree(box,('type',),('类型',),height=9); tree.column('#0',width=580); tree.column('type',width=120)
        merged=dict(self.remote_manifest or {}); merged.update(self.local_manifest or {})
        for p in sorted(merged,key=lambda p:(p.count('/'),p)):
            parent=p.rpartition('/')[0]; parent=parent if tree.exists(parent) else ''
            tree.insert(parent,'end',iid=p,text=p.rpartition('/')[2],values=('文件夹' if merged[p]['kind']=='dir' else human(merged[p]['size']),),open=p.count('/')<1)
        tree.selection_set([p for p in self.scope_paths or [] if tree.exists(p)])
        note=tk.StringVar(value='')
        label(win,size=12,color=MUTED,textvariable=note).pack(anchor='w',padx=26,pady=10)
        row=ctk.CTkFrame(win,fg_color='transparent'); row.pack(fill='x',padx=26,pady=(0,22))
        def chosen():
            paths=list(tree.selection())
            if not paths: note.set('请至少选择一项'); return
            self.scope_paths=paths; self.scope_text.set(f'已选 {len(paths)} 项'); self.files.selection_set(paths); win.destroy()
        def whole(): self.scope_paths=None; self.scope_text.set('整个项目'); win.destroy()
        button(row,'使用选中项',chosen,primary=True).pack(side='right'); button(row,'整个项目',whole).pack(side='left')

    def plan_dialog(self,plan,title,detail,action,execute):
        win=self.dialog(title,860,670); self.detail_dialog=win
        head=ctk.CTkFrame(win,fg_color='transparent'); head.pack(fill='x',padx=28,pady=(24,16))
        label(head,title,25,bold=True).pack(anchor='w')
        label(head,detail,13,MUTED,wraplength=800,justify='left').pack(anchor='w',pady=(8,0))
        s=summary(plan); metrics=ctk.CTkFrame(win,fg_color=PALE,corner_radius=16); metrics.pack(fill='x',padx=28,pady=(0,16))
        label(metrics,f'{s["copy"]} 个文件写入     {s["delete"]} 项删除     {human(s["bytes"])}',17,color=TEAL,bold=True).pack(anchor='w',padx=20,pady=18)
        footer=ctk.CTkFrame(win,fg_color='transparent'); footer.pack(side='bottom',fill='x',padx=28,pady=(12,20))
        label(footer,'覆盖前会保存目标端旧版本',12,MUTED).pack(anchor='w',pady=(0,10))
        checked=tk.BooleanVar(value=False)
        self.detail_checkbox=None
        if s['delete']:
            self.detail_checkbox=ctk.CTkCheckBox(footer,text=f'确认移除 {s["delete"]} 项目标端独有内容',variable=checked,font=(FONT,13),fg_color=TEAL)
            self.detail_checkbox.pack(anchor='w',pady=(0,12))
        row=ctk.CTkFrame(footer,fg_color='transparent'); row.pack(fill='x')
        self.detail_action_buttons=[]
        back=button(row,'返回',win.destroy,width=90,height=40)
        back.pack(side='right',padx=(10,0)); self.detail_action_buttons.append(back)
        primary=button(row,action,None,primary=True,width=170,height=40)
        primary.pack(side='right'); self.detail_action_buttons.append(primary)
        box=ctk.CTkFrame(win,fg_color='transparent'); box.pack(fill='both',expand=True,padx=28)
        pager=ctk.CTkFrame(box,fg_color='transparent'); pager.pack(side='bottom',fill='x',pady=(8,0))
        page_text=tk.StringVar(); label(pager,textvariable=page_text,size=12,color=MUTED).pack(side='left')
        page=[0]; page_size=200; count=len(plan['actions'])
        previous=button(pager,'上一页',None,width=76,height=30); previous.pack(side='right',padx=(8,0))
        following=button(pager,'下一页',None,width=76,height=30); following.pack(side='right')
        tree=self.tree(box,('op','size'),('操作','大小'),height=8); tree.column('#0',width=520); tree.column('op',width=130); tree.column('size',width=110)
        self.detail_tree=tree
        def show_page(delta=0):
            page[0]=max(0,min(max(0,(count-1)//page_size),page[0]+delta))
            first=page[0]*page_size; last=min(first+page_size,count)
            tree.delete(*tree.get_children())
            for a in plan['actions'][first:last]:
                tree.insert('','end',text=a['path'],values=({'copy':'覆盖' if a['before'] else '新增','mkdir':'新建文件夹','delete':'删除'}[a['op']],human(a['after']['size']) if a['op']=='copy' else ''))
            page_text.set(f'{first+1 if count else 0}–{last} / {count} 项')
            previous.configure(state='normal' if first else 'disabled')
            following.configure(state='normal' if last<count else 'disabled')
        previous.configure(command=lambda:show_page(-1)); following.configure(command=lambda:show_page(1))
        self.detail_next_page=following; self.detail_previous_page=previous
        show_page()
        def go():
            if s['delete'] and not checked.get(): messagebox.showinfo('确认删除','请先确认删除清单',parent=win); return
            win.destroy(); execute()
        primary.configure(command=go)

    def submit(self,pid,p,rid,client,plan,direction,source_file=None,source_directory=None):
        if self.peer_info and pid:
            self.config.setdefault('mappings',{}).setdefault(self.peer_info['id'],{})[pid]=rid; self.save()
        super().submit(pid,p,rid,client,plan,direction,source_file=source_file,source_directory=source_directory)

    def requests_layout(self):
        self.header(self.requests,'接收','')
        identity=self.card(self.requests)
        row=ctk.CTkFrame(identity,fg_color='transparent'); row.pack(fill='x',padx=20,pady=14)
        self.icon(row,'device').pack(side='left',padx=(0,12))
        self.identity_name=label(row,self.config['name'],15,bold=True,anchor='w'); self.identity_name.pack(side='left',fill='x',expand=True,anchor='w')
        self.receive_code_button=button(row,'复制配对码',self.copy_code,image=self.icon_image('copy',15),width=130,height=36)
        self.receive_code_button.pack(side='right')
        self.request_cards=ctk.CTkFrame(self.requests,fg_color='transparent'); self.request_cards.pack(fill='x',padx=30,pady=(0,18))
        request_tree_host=ctk.CTkFrame(self.root,fg_color='transparent')
        self.request_tree=self.tree(request_tree_host,('direction','state','time'),('方向','状态','时间'))
        self.request_banner=ctk.CTkFrame(self.content,fg_color=PALE,corner_radius=14,border_color='#b5ded2',border_width=1)
        self.banner_text=tk.StringVar()
        label(self.request_banner,size=13,textvariable=self.banner_text,color=TEAL).pack(side='left',padx=16,pady=12)
        button(self.request_banner,'查看请求',lambda:self.show_page(self.requests),primary=True,width=100,height=32).pack(side='right',padx=12)
        self.peer_banner=ctk.CTkFrame(self.content,fg_color=PALE,corner_radius=14,border_color='#b5ded2',border_width=1)
        self.peer_banner_text=tk.StringVar()
        label(self.peer_banner,size=13,textvariable=self.peer_banner_text,color=TEAL).pack(side='left',padx=16,pady=12)
        button(self.peer_banner,'关闭',self.hide_peer_banner,width=64,height=30).pack(side='right',padx=10)

    def refresh_requests(self):
        if not self.service or not hasattr(self,'request_cards'): return
        with self.service.lock: jobs=list(self.service.jobs.values())
        pending=[j for j in jobs if j['state'] not in TERMINAL]
        count=sum(j['state']=='waiting' for j in pending)
        self.tabs.tab(self.requests,pending=count)
        if count:
            self.banner_text.set(f'收到 {count} 个接收请求，等待你确认')
            self.request_banner.place(relx=.5,rely=1.0,anchor='s',y=-18,relwidth=.90); self.request_banner.lift()
        else: self.request_banner.place_forget()
        signature=tuple((j['id'],j['state'],j['message']) for j in sorted(jobs,key=lambda j:j['created'],reverse=True)[:20])
        if signature==self.request_signature: return
        self.request_signature=signature
        for w in self.request_cards.winfo_children(): w.destroy()
        self.request_tree.delete(*self.request_tree.get_children())
        for j in sorted(jobs,key=lambda j:j['created'],reverse=True)[:20]:
            self.request_tree.insert('','end',iid=j['id'],text=j.get('requester','设备'),values=(j['direction'],j['state'],j['created']))
            card=ctk.CTkFrame(self.request_cards,fg_color=WHITE,corner_radius=14,border_width=1,border_color=LINE); card.pack(fill='x',pady=(0,10))
            kind=j.get('kind')
            fallback={'single-file':f'单文件 · {j.get("filename","")}',
                      'single-directory':f'目录 · {j.get("directory_name","")}'}.get(kind,'项目')
            p=self.config['projects'].get(j.get('project'),{'name':fallback})
            label(card,f'{j.get("requester","另一台设备")}  ·  {p["name"]}',16,bold=True).pack(anchor='w',padx=20,pady=(18,6))
            text=('接收后选择保存位置' if kind in ('single-file','single-directory') else
                  '使用对端内容覆盖本机' if j['direction']=='push' else '使用本机内容覆盖对端')
            label(card,f'{text}    ·    {STATES.get(j["state"])}',13,MUTED).pack(anchor='w',padx=20)
            row=ctk.CTkFrame(card,fg_color='transparent'); row.pack(fill='x',padx=20,pady=16)
            button(row,'查看并确认' if j['state']=='waiting' else '查看详情',lambda jid=j['id']:self.review_id(jid),primary=j['state']=='waiting',width=128).pack(side='right')
            if j['state'] not in TERMINAL: button(row,'拒绝' if j['state']=='waiting' else '取消',lambda jid=j['id']:self.reject_id(jid),width=80).pack(side='right',padx=10)
        if not jobs: label(self.request_cards,'暂无接收请求',14,MUTED).pack(pady=28)

    def review_id(self,jid): self.request_tree.selection_set(jid); self.review()
    def reject_id(self,jid): self.service.cancel(jid,reject=True); self.refresh_requests()

    def backups_layout(self):
        self.header(self.backups,'历史','')
        container=ctk.CTkFrame(self.backups,fg_color='transparent'); container.pack(fill='both',expand=True,padx=30,pady=(0,16))
        self.backup_tree=self.tree(container,('state','time','count'),('状态','时间','变更项'),height=8)
        self.backup_tree.column('#0',width=340); self.backup_tree.column('state',width=110); self.backup_tree.column('time',width=130); self.backup_tree.column('count',width=80)
        self.backup_empty_label=label(self.backups,'暂无历史记录',13,MUTED)
        self.backup_empty_label.place(relx=.5,rely=.49,anchor='center')
        row=ctk.CTkFrame(self.backups,fg_color='transparent'); row.pack(fill='x',padx=30,pady=(0,14))
        self.restore_button=button(row,'恢复旧版本',self.restore_backup,primary=True,state='disabled'); self.restore_button.pack(side='left')
        self.open_backup_button=button(row,'查看备份',self.open_backup,width=108,state='disabled'); self.open_backup_button.pack(side='left',padx=10)
        self.clear_backups_button=button(row,'清理备份',self.clear_backups_dialog,width=108,
                                         fg_color='#f4e9e7',text_color='#9b4b43',hover_color='#eedbd8',state='disabled')
        self.clear_backups_button.pack(side='left')
        button(row,'操作记录',self.open_logs,width=100).pack(side='right')
        label(self.backups,'恢复前会检查文件是否改动',12,MUTED).pack(anchor='w',padx=30,pady=(0,26))

    def open_browser(self):
        if not self.service: messagebox.showinfo('网页版','请先启动监听'); return
        try:
            from .web import open_desktop
            open_desktop(self)
        except Exception as error: messagebox.showerror('网页版启动失败',str(error))

    def settings_layout(self):
        head=ctk.CTkFrame(self.settings,fg_color='transparent'); head.pack(fill='x',padx=30,pady=(30,22))
        label(head,'设置',25,bold=True).pack(side='left')
        button(head,'保存设置',self.apply_settings,primary=True,width=104,height=36).pack(side='right')
        button(head,'打开网页版',self.open_browser,image=self.icon_image('monitor',16),width=124,height=36).pack(side='right',padx=10)
        self.name_var=tk.StringVar(value=self.config['name']); self.code_var=tk.StringVar(value=self.config['code']); self.port_var=tk.StringVar(value=str(self.config['port']))
        device=self.card(self.settings)
        label(device,'本机设备',16,bold=True).pack(anchor='w',padx=22,pady=(18,12))
        row=ctk.CTkFrame(device,fg_color='transparent'); row.pack(fill='x',padx=22,pady=(0,18))
        ctk.CTkEntry(row,textvariable=self.name_var,height=40,width=300,font=(FONT,13)).pack(side='left',fill='x',expand=True)
        pairing=self.card(self.settings)
        label(pairing,'设备配对',16,bold=True).pack(anchor='w',padx=22,pady=(18,6))
        label(pairing,'首次连接时配对一次即可',12,MUTED).pack(anchor='w',padx=22,pady=(0,14))
        row=ctk.CTkFrame(pairing,fg_color='transparent'); row.pack(fill='x',padx=22,pady=(0,18))
        button(row,'配对设备',self.pair_dialog,primary=True,width=122).pack(side='left')
        button(row,'复制本机配对码',self.copy_code,width=152).pack(side='left',padx=10)
        transfer=self.card(self.settings)
        label(transfer,'传输速度',16,bold=True).pack(anchor='w',padx=22,pady=(18,8))
        row=ctk.CTkFrame(transfer,fg_color='transparent'); row.pack(fill='x',padx=22,pady=(0,18))
        label(row,'并发传输文件数',13).pack(side='left')
        self.parallel_var=tk.StringVar(value=str(configured_parallel_files(self.config.get('parallel_files',DEFAULT_PARALLEL_FILES))))
        self.parallel_choice=Choice(row,state='readonly',values=[str(value) for value in range(1,MAX_PARALLEL_FILES+1)],
                                    variable=self.parallel_var,width=90)
        self.parallel_choice.pack(side='left',padx=(14,8))
        label(row,'个    两端按较低设置运行',12,MUTED).pack(side='left')
        projects=self.card(self.settings)
        row=ctk.CTkFrame(projects,fg_color='transparent'); row.pack(fill='x',padx=22,pady=(18,10))
        label(row,'我的项目',16,bold=True).pack(side='left'); button(row,'添加',self.add_project,image=self.icon_image('folder-plus',16),width=92,height=32).pack(side='right')
        self.projects_area=ctk.CTkFrame(projects,fg_color='transparent'); self.projects_area.pack(fill='x',padx=22,pady=(0,18))
        other=self.card(self.settings)
        label(other,'工具',16,bold=True).pack(anchor='w',padx=22,pady=(18,10))
        actions=ctk.CTkFrame(other,fg_color='transparent'); actions.pack(fill='x',padx=18,pady=(0,18))
        actions.grid_columnconfigure(0,weight=1); actions.grid_columnconfigure(1,weight=1)
        self.settings_tool_buttons=[]
        tools=[('连接与网络',self.advanced_settings,'network',False),
               ('打开数据目录',lambda:os.startfile(self.data),'folder-open',False),
               ('操作记录',self.open_logs,'file-text',False),
               ('清空软件数据',self.reset_app_data,'trash-2',True)]
        for index,(text,command,kind,danger) in enumerate(tools):
            action_button=button(actions,text,command,image=self.icon_image(kind,16),width=260,height=40,anchor='w',
                                 fg_color='#f9ecea' if danger else PALE,
                                 text_color='#a23d35' if danger else INK,
                                 hover_color='#f1dcda' if danger else '#dcebe5')
            action_button.grid(
                       row=index//2,column=index%2,sticky='ew',padx=(0,8) if index%2==0 else (8,0),pady=4)
            self.settings_tool_buttons.append(action_button)
        self.network_label=tk.StringVar()
        hidden=ttk.Frame(self.root); self.logbox=tk.Text(hidden,state='disabled',wrap='word')

    def refresh_backups(self):
        super().refresh_backups()
        available=bool(self.backup_tree.get_children())
        self.restore_button.configure(state='normal' if available else 'disabled',
                                      fg_color=TEAL if available else '#e7ece9',
                                      text_color='white' if available else '#97a39d')
        self.open_backup_button.configure(state='normal' if available else 'disabled',
                                          fg_color=PALE if available else '#edf0ee',
                                          text_color=INK if available else '#97a39d')
        try: has_backup_data=(self.data/'backups').is_dir() and any((self.data/'backups').iterdir())
        except OSError: has_backup_data=False
        self.clear_backups_button.configure(state='normal' if has_backup_data else 'disabled')
        if available: self.backup_empty_label.place_forget()
        else: self.backup_empty_label.place(relx=.5,rely=.49,anchor='center')

    def backup_cleanup_choices(self):
        choices=['全部项目']; roots={'全部项目':None}; known=set()
        projects=[dict(value,id=pid) for pid,value in self.config['projects'].items()]
        labels,ids=project_choice_options(projects)
        for display,pid in zip(labels,ids):
            root=self.config['projects'][pid].get('path')
            if not isinstance(root,str) or not root: continue
            key=os.path.normcase(os.path.realpath(Path(root).absolute())); known.add(key)
            choice=f'项目 · {display}'
            choices.append(choice); roots[choice]=root
        used={value.casefold() for value in choices}
        for _,journal in self.backup_records.values():
            root=journal.get('root')
            if not isinstance(root,str) or not root: continue
            key=os.path.normcase(os.path.realpath(Path(root).absolute()))
            if key in known: continue
            known.add(key); path=Path(root)
            choice=f'历史项目 · {path.name or root}'
            if choice.casefold() in used:
                choice=f'{choice} · {path.parent.name or path.anchor}'
            if choice.casefold() in used: choice=f'{choice} · {root}'
            used.add(choice.casefold()); choices.append(choice); roots[choice]=root
        return choices,roots

    def clear_backups_dialog(self):
        active=self.busy or (self.service and any(j['state'] not in TERMINAL for j in self.service.jobs.values()))
        if active:
            messagebox.showinfo('任务处理中','请先完成或取消当前任务'); return
        choices,roots=self.backup_cleanup_choices()
        win=self.dialog('清理备份',560,300)
        label(win,'清理备份',22,bold=True).pack(anchor='w',padx=28,pady=(24,14))
        card=self.card(win)
        label(card,'清理范围',12,MUTED).pack(anchor='w',padx=18,pady=(16,8))
        selection=Choice(card,values=choices,width=468,height=44,font=(FONT,13),dropdown_font=(FONT,13),
                         corner_radius=11,border_width=1,border_color='#d8e4de',
                         fg_color=WHITE,text_color=INK,button_color='#edf4f0',
                         button_hover_color='#deebe5',dropdown_fg_color=WHITE,
                         dropdown_text_color=INK,dropdown_hover_color='#e8f3ef')
        selection.set(choices[0]); selection.pack(fill='x',padx=18,pady=(0,16))
        row=ctk.CTkFrame(win,fg_color='transparent'); row.pack(fill='x',padx=30,pady=(4,20))
        def clear_selected():
            choice=selection.get()
            if choice not in roots: return
            root=roots[choice]; scope='全部项目' if root is None else choice
            if not messagebox.askyesno('清理备份',f'清空{scope}的备份历史？\n此操作无法撤销',parent=win): return
            win.destroy()
            self.work('正在清理备份…',lambda:clear_backups(self.data,root),
                      lambda count:self.backups_cleared(scope,count))
        button(row,'清理备份',clear_selected,width=120,height=40,
               fg_color='#a44e45',text_color=WHITE,hover_color='#873c35',corner_radius=10).pack(side='right')
        button(row,'取消',win.destroy,width=108,height=40,
               fg_color=WHITE,text_color=INK,hover_color='#f1f5f3',
               border_width=1,border_color=LINE,corner_radius=10).pack(side='right',padx=(0,10))
        return win

    def backups_cleared(self,scope,count):
        self.refresh_backups(); self.invalidate()
        self.log(f'已清理备份：{scope} · {count} 条记录')
        messagebox.showinfo('清理完成',f'已清理 {count} 条备份记录')

    def reset_app_data(self):
        active=self.busy or (getattr(self,'browser_model',None) and self.browser_model.busy) or (self.service and (self.service.project_locks or any(j['state'] not in TERMINAL for j in self.service.jobs.values())))
        if active:
            messagebox.showinfo('暂时不能清理','请先完成或取消当前任务'); return
        confirmed=messagebox.askyesno('清空软件数据',
            '清除设置、配对、收藏、日志、历史和备份\n项目文件保留，操作无法撤销')
        if not confirmed: return
        if getattr(self,'browser_model',None): self.browser_model.close()
        old_service=self.service; self.service=None
        self.disconnect_active_connection()
        self.close_logger()
        self.busy=True; self.status.set('正在清空软件数据…'); self.update_work_state()
        def clear():
            try:
                if old_service: old_service.close()
                clear_data_directory(self.data)
                self.scan_cache.clear()
                config=default_config(self.args)
                self.events.put(('reset-complete',config))
            except Exception as error:
                self.events.put(('reset-error',str(error)))
        threading.Thread(target=clear,daemon=True).start()

    def finish_data_reset(self,config,error=None):
        if error:
            self.setup_logger(); self.save(); self.start_service()
            self.busy=False; self._work_state_signature=None; self.update_work_state()
            self.status.set('清理未完成，已恢复原有设置')
            messagebox.showerror('清理失败',error); return
        self.config=config; self.setup_logger(); self.save()
        self.client=None; self.peer_info=None; self.connection_session=None; self.connection_target=None
        self.connection_last_seen=0; self.connection_ping_running=False; self.connection_ping_failures=0
        self.disconnected_addresses.clear(); self.disconnected_sessions.clear(); self.device_signature=None; self.request_signature=None
        self.local_manifest=self.remote_manifest=None; self.scanned_pair=None; self.scope_paths=None
        self.address.set(''); self.peer_text.set('选择一台设备'); self.clear_remote_options()
        self.remote_name.configure(text='')
        self.target_box.pack_forget(); self.visual_connection=None
        self.refresh_send_state()
        self.name_var.set(self.config['name']); self.code_var.set(self.config['code']); self.port_var.set(str(self.config['port']))
        self.local_device_name.configure(text=self.config['name'])
        if hasattr(self,'identity_name'): self.identity_name.configure(text=self.config['name'])
        self.logbox.configure(state='normal'); self.logbox.delete('1.0','end'); self.logbox.configure(state='disabled')
        self.refresh_projects(); self.refresh_projects_page(); self.refresh_backups()
        self.refresh_devices(); self.start_service(); self.refresh_requests(); self.show_page(self.workspace)
        self.busy=False; self._work_state_signature=None; self.update_work_state()
        self.status.set('软件数据已清空'); self.primary_hint.set('软件数据已清空')

    def refresh_projects_page(self):
        if not hasattr(self,'projects_area'): return
        for w in self.projects_area.winfo_children(): w.destroy()
        if not self.config['projects']: label(self.projects_area,'还没有项目，先添加文件夹',13,MUTED).pack(anchor='w',pady=10)
        for pid,p in self.config['projects'].items():
            row=ctk.CTkFrame(self.projects_area,fg_color='transparent'); row.pack(fill='x',pady=7)
            info=ctk.CTkFrame(row,fg_color='transparent'); info.pack(side='left',fill='x',expand=True)
            label(info,p['name'],14,bold=True).pack(anchor='w')
            label(info,p['path'],11,MUTED,wraplength=470,justify='left').pack(anchor='w')
            button(row,'管理',lambda x=pid:self.manage_id(x),width=70,height=34).pack(side='right')

    def manage_id(self,pid):
        if self.busy:
            messagebox.showinfo('任务处理中','请先完成当前同步'); return
        self.local_choice.current(self.local_ids.index(pid)); self.local_changed(); self.manage_project()

    def manage_project(self):
        try: pid,p=self.local()
        except SyncError as exc: messagebox.showinfo('项目设置',str(exc)); return
        if self.busy or (self.service and any(j['project']==pid and j['state'] not in TERMINAL for j in self.service.jobs.values())):
            messagebox.showinfo('项目使用中','请先完成该项目的待处理任务'); return
        win=self.dialog('项目设置',660,480)
        label(win,p['name'],21,bold=True).pack(anchor='w',padx=26,pady=(24,6))
        label(win,p['path'],11,MUTED,wraplength=600,justify='left').pack(anchor='w',padx=26,pady=(0,18))
        label(win,'同步时跳过的内容',13,bold=True).pack(anchor='w',padx=26,pady=(0,6))
        label(win,'每行一条规则，留空则同步全部文件',11,MUTED).pack(anchor='w',padx=26,pady=(0,10))
        rules=ctk.CTkTextbox(win,height=170,font=(FONT,12),fg_color=WHITE,corner_radius=10,
                             border_width=1,border_color=LINE,wrap='none')
        rules.pack(fill='both',expand=True,padx=26); rules.insert('1.0','\n'.join(p.get('excludes',[])))
        row=ctk.CTkFrame(win,fg_color='transparent'); row.pack(fill='x',padx=26,pady=18)
        def save():
            p['excludes']=[x.strip() for x in rules.get('1.0','end').splitlines() if x.strip()]
            self.save(); self.invalidate(); win.destroy()
        def remove():
            if messagebox.askyesno('移除项目','仅移除登记，保留项目文件',parent=win):
                del self.config['projects'][pid]; self.save(); self.refresh_projects(); win.destroy()
        button(row,'打开文件夹',lambda:os.startfile(p['path']),image=self.icon_image('folder-open',15)).pack(side='left')
        button(row,'移除项目',remove,width=100).pack(side='left',padx=8)
        button(row,'保存',save,primary=True,width=90).pack(side='right')

    def advanced_settings(self):
        win=self.dialog('连接与网络',640,470)
        self.code_var.set(self.config['code']); self.port_var.set(str(self.config['port']))
        label(win,'连接与网络',22,bold=True).pack(anchor='w',padx=28,pady=(24,16))
        label(win,'监听端口',13,MUTED).pack(anchor='w',padx=28)
        ctk.CTkEntry(win,textvariable=self.port_var,height=40,width=180,font=(FONT,13)).pack(anchor='w',padx=28,pady=(6,16))
        label(win,'本机配对码',13,MUTED).pack(anchor='w',padx=28)
        self.code_entry=ctk.CTkEntry(win,textvariable=self.code_var,height=40,show='•',width=580,font=(FONT,13)); self.code_entry.pack(fill='x',padx=28,pady=(6,14))
        label(win,size=12,color=MUTED,textvariable=self.network_label,wraplength=570,justify='left').pack(anchor='w',padx=28,pady=8)
        label(win,'连接失败时，请检查局域网和防火墙',12,MUTED,wraplength=570,justify='left').pack(anchor='w',padx=28,pady=8)
        button(win,'保存',lambda:self.save_advanced(win),primary=True,width=90).pack(anchor='e',padx=28,pady=16)

    def save_advanced(self,win):
        if self.apply_settings(): win.destroy()

    def open_logs(self):
        win=self.dialog('操作记录',820,560)
        label(win,'操作记录',24,bold=True).pack(anchor='w',padx=24,pady=20)
        text=ctk.CTkTextbox(win,font=(FONT,13),fg_color=WHITE,corner_radius=14); text.pack(fill='both',expand=True,padx=24,pady=(0,24))
        try: value=self.logfile.read_text('utf-8')[-150000:]
        except OSError: value='暂无记录'
        text.insert('1.0',value); text.configure(state='disabled'); text.see('end')

    def copy_code(self):
        self.root.clipboard_clear(); self.root.clipboard_append(self.config['code'])
        self.status.set('本机配对码已复制'); self.set_hint('本机配对码已复制')
        self.receive_code_button.configure(text='已复制')
        self.root.after(3000,lambda:self.receive_code_button.configure(text='复制配对码'))

    def apply_settings(self):
        name=self.name_var.get().strip()
        if not name:
            messagebox.showerror('设备名称无效','请输入设备名称'); return False
        if len(name)>80:
            messagebox.showerror('名称过长','最多 80 个字符'); return False
        code=self.code_var.get().strip(); raw_port=self.port_var.get().strip()
        try:
            parallel_files=int(self.parallel_var.get())
            if not 1<=parallel_files<=MAX_PARALLEL_FILES: raise ValueError()
        except (TypeError,ValueError):
            messagebox.showerror('并发设置无效',f'请选择 1 到 {MAX_PARALLEL_FILES}')
            return False
        try: port=int(raw_port)
        except ValueError: port=None
        if code==self.config['code'] and port==self.config['port']:
            self.config.update(name=name,parallel_files=parallel_files,parallel_files_custom=True); self.save()
            if self.service: self.service.config=self.config
            self.identity_name.configure(text=name); self.local_device_name.configure(text=name)
            self.refresh_devices(); return True
        if not super().apply_settings(): return False
        self.config['parallel_files']=parallel_files; self.config['parallel_files_custom']=True; self.save()
        if self.service: self.service.config=self.config
        if not self.service: return False
        self.identity_name.configure(text=self.config['name']); self.local_device_name.configure(text=self.config['name']); self.connected_visual()
        return True

    def start_service(self):
        super().start_service()
        self.ready_label.configure(text='可接收' if self.service else '未启动',text_color=TEAL if self.service else '#b44f46')
        self.ready_dot.configure(fg_color=TEAL if self.service else '#b44f46')
