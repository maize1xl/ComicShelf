"""Run the configured backend or test against a local Windows PostgreSQL cluster."""
import os
from pathlib import Path
import subprocess
import sys

root = Path(__file__).resolve().parent
os.chdir(root)
if sys.argv[1:] not in ([], ['test']):
    sys.exit('Usage: python dev.py [test]')

env = os.environ.copy()
if not sys.argv[1:]:
    if not env.get('COMICSHELF_DATABASE_URL'):
        sys.exit('Set COMICSHELF_DATABASE_URL before starting the server.')
    if not env.get('COMICSHELF_SETUP_KEY') and Path('.local/setup.key').is_file():
        env['COMICSHELF_SETUP_KEY'] = Path('.local/setup.key').read_text().strip()
    env.setdefault('COMICSHELF_ADDR', '127.0.0.1:8080')
    sys.exit(subprocess.call([root / 'bin/comicshelf.exe'], env=env))

# Tests never inherit the deployment connection string.
env.pop('COMICSHELF_DATABASE_URL', None)
env.pop('COMICSHELF_SETUP_KEY', None)
pg = root / '.local/node_modules/@embedded-postgres/windows-x64/native/bin/pg_ctl.exe'
data = root / '.local/pg'
go = root / '.workbuddy/tools/go/bin/go.exe'
password = Path('.local/pgpass').read_text().strip()
env['COMICSHELF_TEST_URL'] = f'postgres://comicshelf:{password}@127.0.0.1:55432/postgres?sslmode=disable'
subprocess.run([pg, 'start', '-w', '-D', data, '-l', root / '.local/postgres.log', '-o', '-p 55432 -h 127.0.0.1'], check=True, env=env)
try:
    sys.exit(subprocess.call([go, 'test', '-tags', 'nomsgpack', '-count=1', '-v', './...'], env=env))
finally:
    subprocess.run([pg, 'stop', '-D', data, '-m', 'fast', '-w'], check=True, env=env)
