from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
import os, secrets, subprocess
os.chdir(Path(__file__).resolve().parent)
token = secrets.token_urlsafe(24)
job = None
class UI(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path != '/' or self.headers.get('Host') != '127.0.0.1:18766':
            return self.send_error(404)
        state = 'Ready' if job is None else ('Building' if job.poll() is None else f'Finished: exit {job.returncode}')
        body = f'<meta name="viewport" content="width=device-width"><h1>RK3566 AgentArts</h1><p>{state}</p><form method="post" action="/build/{token}"><button>Build ARM64 image</button></form><a href="/">Refresh status</a>'.encode()
        self.send_response(200)
        self.send_header('Content-Type','text/html; charset=utf-8')
        self.send_header('X-Frame-Options','DENY')
        self.end_headers()
        self.wfile.write(body)
    def do_POST(self):
        global job
        if self.headers.get('Host') != '127.0.0.1:18766' or self.path != '/build/'+token: return self.send_error(403)
        if job is None or job.poll() is not None:
            with open('build.log','w') as log: job=subprocess.Popen(['bash','build.sh'],stdout=log,stderr=subprocess.STDOUT)
        self.send_response(303)
        self.send_header('Location','/')
        self.end_headers()
HTTPServer(('127.0.0.1',18766),UI).serve_forever()
