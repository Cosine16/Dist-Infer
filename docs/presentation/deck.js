const slides = document.querySelector('.slides')
let chapter
function page(title, body, note) {
  const section = document.createElement('section')
  section.innerHTML = `<header>Dist-infer<span>${chapter}</span></header>
    <main>${title ? '<h2>'+title+'</h2>' : ''}${body}</main>
    <footer>AI 辅助编程　 /　课程项目展示<span>${String(slides.children.length+1).padStart(2,'0')}</span></footer>
    <aside class="notes">${note}</aside>`
  slides.append(section)
}
function table(rows){
  return '<table>'+rows.map(row=>'<tr><td>'+row.split('|').join('</td><td>')+'</td></tr>').join('')+'</table>'
}
function screen(name,alt,copy){
  return `<div class="screen"><a href="${name}.png" target="_blank" rel="noopener"><img src="${name}.png" alt="${alt}"></a><div>${copy}<br><small>本机实测 · 点击图像放大</small></div></div>`
}
chapter='01  /  软件测试中的一个问题'
page('', '<h1>Dist<em>-</em>infer</h1><h2>管理和调试本地大模型推理服务</h2><p>从商城测试助手 Testy 的一次接口点评说起</p>',
'0:00｜我在软件测试课做商城接口测试时，需要一个助手解释接口结果。今天展示的是支撑这类助手的推理服务。它能启动模型、给请求选择实例，还能在请求送到模型前暂停它。')
page('未登录时查看购物车，应该看到什么？',
'<pre>GET /api/cart　　　未携带登录凭据\n\nHTTP 401　　　　　需要身份验证</pre><p>购物车属于当前用户。这个用例里，拒绝访问符合预期。</p><small>软件测试课 · 选取商城接口作为示例，使用构造的测试数据</small>',
'0:40｜假设我是测试同学。看到红色的 401，很容易先报一个缺陷。但购物车要区分用户，我要先核对身份条件，再设计登录后的对照用例。')
page('Testy 帮测试同学读懂接口结果。',
'<p>商城记录请求方法、路由和状态，Testy 把脱敏摘要交给模型。</p><blockquote>未登录访问购物车返回 401。下一步该测什么？</blockquote><p>当点评迟迟没有出现，开发者需要查到请求停在哪一步。</p>',
'1:35｜Testy 是商城里的测试助手。它能给出短评，也可能使用降级文案。页面上有一句话，还不能确定模型成功执行过。接下来换到开发者视角。')
page('Dist-infer 负责把问题送到模型。', '<div class="flow"><span>调用方<small>提交问题</small></span>→<span class="focus">调度器<small>选实例、排队、追踪</small></span>→<span>推理实例<small>生成回答</small></span></div><p>一个入口可以连接多台设备。每次请求由一个可用实例完成。</p><small>今天用脚本重放 Testy 场景，在本机验证从调度到回答的过程。</small>',
'2:25｜启动器负责准备服务，推理实例是加载好模型、可以回答问题的进程。模型名 chat 是入口对外的名字。今天只跑本机，稍后解释增加第二台机器的条件。')
chapter='02  /  三个操作界面'
page('启动器　把模型跑起来',`<div class="launcher"><div>Dist-Infer<br><strong>运行概览</strong>节点设置<br>本机模型<br>下载模型<br>存储位置</div><div><strong>运行概览</strong><p>本机服务 <span>启动</span></p><p>尚未选择模型 <span>选择文件</span></p><p>可用实例 <span>—</span></p><p>分布式管理面板 <span>打开管理面板</span></p><p>测试问答 <span>发送测试</span></p></div></div><small>Windows 启动器 0.2.0 界面示意 · 选择 GGUF 模型文件，启动后等待可用实例出现</small>`,
'3:15｜这是按启动器源码还原的操作位置。节点设置决定主机或工作机角色。启动器调用 Manager 管理进程。今天实机使用独立调试构建，已预热模型，不在现场切换构建。')
page('调度器　看哪台机器能接单',screen('monitor','服务调度监视器中有一个可用实例','<b>可用后端 1 / 1</b><p>本机有一个实例通过健康检查。</p><b>并发 0 / 1</b><p>它有一个空闲执行槽。</p>'),
'4:15｜指着拓扑中间的 local-model，它提供 chat。当多台机器提供同一个模型，调度器轮询健康且有空位的实例。没有空位时先排队，等待有上限。')
page('调试器　在模型执行前暂停请求',screen('debug','调度调试面板拦截一条 chat 请求','<b>调试等待 1 / 2</b><p>一条请求命中规则。</p><b>执行中 0</b><p>此时还没有占用模型。</p>'),
'5:15｜调度调试是网页里的面板。设置拦截下一条之后，可以让某个请求停在派发前，观察等待和执行的区别。放行后仍按正常调度规则处理。')
chapter='03  /  AI 辅助编程'
page('让 AI 写调用脚本，先检查接口约定。','<blockquote>写一个 PowerShell 脚本，把购物车用例发给本机模型，打印回答和请求 ID。</blockquote><p>初版脚本附带了 <code>stream: false</code>。</p><p><b>实跑结果　HTTP 400</b>　请求在校验阶段被拒绝。</p>',
'6:15｜这是准备本次演示时实际遇到的错误。上面是任务概述。先定位到调试器没有命中，再读服务端说明，发现接口连 false 都不接收。')
page('删掉一个字段，重新验证整条路径。','<pre>POST /v1/chat/completions\n{\n  "model": "chat",\n  "messages": [ … ],\n  "max_tokens": 80\n}</pre><p>验收条件　<b>有回答</b>，而且调试器、客户端与追踪页的 ID 一致。</p>',
'7:20｜这里省略了提问正文。让 AI 辅助改脚本，再把验证条件写成浏览器自动化测试。GitHub 版本管理截图可在此切出，展示对应变更。')
chapter='04  /  现场演示'
page('现在重放购物车用例。','<blockquote>商城测试中，未登录访问购物车返回 HTTP 401。用一句话建议下一步测试。</blockquote><p>① 选择 chat，拦截下一条　　② 发送请求　　③ 放行</p><p><a href="http://127.0.0.1:19280/" target="_blank" rel="noopener">打开本机调度器 ↗</a></p>',
'8:30｜切到课前已经连接的面板，避免刷新。先看 1/1，再点击开启调试，选择 chat，拦截下一条。第二个终端运行 case.ps1。指明客户端仍在等待，记录 ID 末四位，60 秒内点放行。请老师指定何时放行。')
page('用同一个 ID 找回这次调用。',screen('trace','请求追踪中查询本次完成的推理','<b>先看终端</b><p>记录返回的 ID 和回答。</p><b>再看请求追踪</b><p>点开同一 ID，查看各阶段耗时。</p>'),
'11:00｜关闭面板，点请求追踪，进入对应 ID。区分调试停留和模型执行时间。再发一次不拦截的请求，观察人工等待阶段消失。截图来自彩排，现场 ID 会变化。')
page('调用成功，回答也可信吗？','<small>本机彩排 · 模型原始回答</small><blockquote>建议测试时，增加用户身份验证流程，确保在未登录的情况下也能正确访问购物车。</blockquote><p><b>人工复核</b>　这个建议违背了购物车的登录要求。</p>',
'13:00｜先读现场回复。若本次回答正确，再展示这条曾经出现过的反例。HTTP 200 只能说明这次推理返回了内容。测试预期来自业务规则。')
page('把建议改成能执行的测试用例。',table(['前置条件|操作|预期结果','未登录|查看购物车|拒绝访问，不返回商品','用户 A 已登录|查看购物车|只显示 A 的商品','切到用户 B|再次查看|不出现 A 的商品'])+'<small>预先给两个账户放入不同商品，按账户核对响应内容。</small>',
'14:30｜这是待执行的商城测试设计。用两个账号区分数据归属，空购物车很难发现串号。老师可以任选一个条件追问。')
chapter='05  /  验证范围与下一步'
page('Testy 接入还差一次协议适配。',table(['Testy 现有调用|Spring AI 使用流式请求，逐段接收回答','本次调度接口|仅接收非流式请求，直接拒绝 stream 字段','下一次联调|适配请求与模型名，再核对实际点评来源'])+'<p>验收目标　商城操作触发点评，模型返回可追踪，页面显示模型结果。</p>',
'15:50｜当前脚本只重放场景。Testy 原有本地服务保持原样。联调时还要确认客户端序列化字段、超时、降级和页面展示，检查 source 是 model。')
page('第二台主机能带来什么？','<div class="flow"><span>同一入口<small>chat</small></span>→<span class="focus">调度器<small>按空闲容量分配</small></span>→<span>主机 A　/　B<small>各运行一个实例</small></span></div><p>两台都健康时，连续发六次，再同时发六次。</p><small>双机验收计划 · 核对实例分配、等待数量、失败记录和恢复后的新请求。</small>',
'17:15｜这次现场验证的是本机 HTTP 路径。跨机稳定性必须在目标网络另测。两台主机各自加载模型，一次请求落在一个实例。')
page('这次演示验证了什么？','<h2><em>一条请求</em>，从发出到返回都能核对。</h2><p>启动器准备服务，调度器选择实例，调试器让我们在派发前暂停并检查。</p><p>判断回答能否变成测试用例，仍然要回到业务规则。</p>',
'18:40｜总结 AI 辅助完成了脚本和回归检查，协议约束与业务判断由实测和人工复核把关。余下时间让老师指定一次新的拦截或追踪。')
Reveal.initialize({width:1280,height:720,margin:0.03,center:false,hash:true,controls:false,transition:'fade',plugins:[RevealNotes]})
