"""Prime Tcl's library path before Tkinter creates its first interpreter."""
import ctypes
import os
from pathlib import Path
import sys


def _initialize_packaged_tcl():
    if os.name != 'nt' or not getattr(sys, 'frozen', False):
        return
    bundle = Path(sys._MEIPASS)
    tcl_library = bundle / '_tcl_data'
    tk_library = bundle / '_tk_data'
    tcl_dll = bundle / 'tcl86t.dll'
    if not (tcl_library.is_dir() and tk_library.is_dir() and tcl_dll.is_file()):
        return

    tcl = ctypes.WinDLL(str(tcl_dll))
    tcl.Tcl_FindExecutable.argtypes = [ctypes.c_char_p]
    tcl.Tcl_CreateInterp.restype = ctypes.c_void_p
    tcl.Tcl_SetVar.argtypes = [ctypes.c_void_p, ctypes.c_char_p, ctypes.c_char_p, ctypes.c_int]
    tcl.Tcl_SetVar.restype = ctypes.c_char_p
    tcl.Tcl_Init.argtypes = [ctypes.c_void_p]
    tcl.Tcl_Init.restype = ctypes.c_int
    tcl.Tcl_DeleteInterp.argtypes = [ctypes.c_void_p]
    tcl.Tcl_GetStringResult.argtypes = [ctypes.c_void_p]
    tcl.Tcl_GetStringResult.restype = ctypes.c_char_p

    tcl.Tcl_FindExecutable(str(sys.executable).encode('utf-8'))
    interp = tcl.Tcl_CreateInterp()
    if not interp:
        raise RuntimeError('无法初始化 Tcl 运行环境')
    try:
        for name, value in (('TCL_LIBRARY', tcl_library), ('TK_LIBRARY', tk_library)):
            tcl.Tcl_SetVar(interp, f'env({name})'.encode('ascii'), str(value).encode('utf-8'), 1)
        if tcl.Tcl_Init(interp) != 0:
            detail = tcl.Tcl_GetStringResult(interp).decode('utf-8', 'replace')
            raise RuntimeError(detail or '无法初始化 Tcl 运行环境')
    finally:
        tcl.Tcl_DeleteInterp(interp)


_initialize_packaged_tcl()
