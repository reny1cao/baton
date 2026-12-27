# A page that shows what an iPhone does with the strip behind the clock, for an app on the Home Screen.
import http.server, urllib.parse
class H(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_GET(self):
        v = urllib.parse.urlparse(self.path).path.strip('/') or 'default'
        tag = '' if v == 'none' else f'<meta name="apple-mobile-web-app-status-bar-style" content="{v}">'
        b = f'''<!doctype html><html><head><meta charset=utf-8><title>Lab {v}</title><meta name=viewport content="width=device-width,initial-scale=1,viewport-fit=cover">
<meta name="apple-mobile-web-app-capable" content="yes"><meta name="theme-color" content="#ffffff">{tag}
<style>html,body{{margin:0;background:#fff;overflow:hidden}}#p{{position:fixed;inset:0;height:100dvh;overflow:auto;background:none}}
#in{{height:3000px;background:repeating-linear-gradient(#f9c 0 30px,#fff 30px 60px);font:15px -apple-system}}
.k{{position:fixed;left:20px;right:20px;top:200px;background:#fff;padding:10px;z-index:9}}button{{font:20px -apple-system;padding:10px;margin:4px;border:1px solid}}
#f{{position:fixed;left:0;right:0;top:0;z-index:5}}</style></head><body><div id=p><div id=in></div></div><div class=k><pre id=r></pre>
<button onclick="document.querySelector('[name=theme-color]').content='#22cc44';say()">Btheme</button>
<button onclick="document.body.style.background=document.documentElement.style.background='#ffcc00';say()">Bbody</button>
<button onclick="let f=document.getElementById('f')??document.body.appendChild(Object.assign(document.createElement('div'),{{id:'f'}}));f.style.cssText='height:calc(env(safe-area-inset-top) + 30px);background-color:#33bbff';say()">Bfixed</button>
<button onclick="document.getElementById('f').style.backgroundColor='#ff5533';say()">Bfixed2</button>
<button onclick="let f=document.getElementById('f');f.style.background='linear-gradient(#55ff77,transparent)';say()">Bgrad</button>
<button onclick="document.getElementById('f').remove();say()">Bgone</button>
<button onclick="document.body.style.background=document.documentElement.style.background='#111';document.getElementById('in').style.background='#333';say()">Bdark</button></div>
<script>const say=()=>{{const d=document.createElement('div');d.style.cssText='position:fixed;padding-top:env(safe-area-inset-top);padding-bottom:env(safe-area-inset-bottom)';document.body.append(d);const c=getComputedStyle(d);r.textContent=`{v} top ${{c.paddingTop}} bottom ${{c.paddingBottom}}\\ninner ${{innerWidth}}x${{innerHeight}} screen ${{screen.width}}x${{screen.height}}\\nalone ${{navigator.standalone}} timeline ${{CSS.supports('animation-timeline:scroll()')}}\\n${{navigator.userAgent.match(/Version.*/)}}`;d.remove()}};say();setInterval(say,1000)</script></body></html>'''.encode()
        self.send_response(200); self.send_header('Content-Type', 'text/html'); self.send_header('Content-Length', str(len(b))); self.end_headers(); self.wfile.write(b)
http.server.ThreadingHTTPServer(('127.0.0.1', 7997), H).serve_forever()
