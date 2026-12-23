"""Seed a personal home without overwriting an existing notebook."""
import os
from pathlib import Path
import stat
import tempfile

os.umask(0o077)
home = Path("/home/lab")
info = home.stat()
if (info.st_uid, info.st_gid) != (1000, 1000) or info.st_mode & 0o077:
    raise SystemExit("Unexpected Lab home ownership or permissions")

source = Path("/opt/synapse/experiment-v1.ipynb")
target = home / source.name
with tempfile.NamedTemporaryFile(dir=home) as tmp:
    tmp.write(source.read_bytes())
    tmp.flush()
    try:
        os.link(tmp.name, target)
    except FileExistsError:
        if not stat.S_ISREG(target.lstat().st_mode):
            raise SystemExit("Expected a regular notebook file")

os.execvp("jupyterhub-singleuser", ["jupyterhub-singleuser"])
