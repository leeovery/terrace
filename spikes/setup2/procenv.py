"""Read another process's environment without ps: sysctl KERN_PROCARGS2, the
call ps makes, and task_for_pid, the way into its memory. Prints yes or no and
the stand-in secret only."""
import ctypes
import re
import sys

pid = int(sys.argv[1])
libc = ctypes.CDLL("/usr/lib/libSystem.B.dylib", use_errno=True)

argmax = ctypes.c_int(0)
size = ctypes.c_size_t(ctypes.sizeof(argmax))
libc.sysctl((ctypes.c_int * 2)(1, 8), 2, ctypes.byref(argmax), ctypes.byref(size), None, 0)
buf = ctypes.create_string_buffer(argmax.value)
size = ctypes.c_size_t(argmax.value)
if libc.sysctl((ctypes.c_int * 3)(1, 49, pid), 3, buf, ctypes.byref(size), None, 0) != 0:
    print(f"sysctl KERN_PROCARGS2: no (errno {ctypes.get_errno()})")
else:
    m = re.search(rb"TERRACE_SPIKE_SECRET=([^\x00]*)", buf.raw[: size.value])
    print("sysctl KERN_PROCARGS2: " + ("yes " + m.group(1).decode() if m else "read, secret not found"))

self_port = ctypes.c_uint.in_dll(libc, "mach_task_self_")
task = ctypes.c_uint(0)
kr = libc.task_for_pid(self_port, pid, ctypes.byref(task))
print("task_for_pid: " + ("yes" if kr == 0 else f"no (kern_return {kr})"))
