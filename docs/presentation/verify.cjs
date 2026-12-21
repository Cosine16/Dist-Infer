const {chromium}=require('playwright-core')
const assert=require('node:assert/strict')
const {execFile}=require('node:child_process')
const send=require('node:util').promisify(execFile)
;(async()=>{
  const browser=await chromium.launch({channel:'chrome'})
  try {
    const page=await browser.newPage({viewport:{width:1440,height:900}})
    page.setDefaultTimeout(15000)
    const click=name=>page.getByRole('button',{name,exact:true}).first().click()
    const url='http://127.0.0.1:19280/'
    await page.goto(url)
    await page.getByText('1 / 1',{exact:true}).first().waitFor()
    await click('调度调试')
    await page.getByLabel('管理员令牌').fill(process.env.CLUSTER_ADMIN_TOKEN)
    await click('连接调试')
    await click('开启调试')
    await page.getByLabel('拦截公开模型').selectOption('chat')
    await click('拦截下一条')
    await page.getByText(/等待下一条匹配请求/).waitFor()
    const result=send('pwsh',['-NoProfile','-File','case.ps1'],{timeout:100000,env:{...process.env,CLUSTER_ADMIN_TOKEN:''}}).catch(error=>({error}))
    await page.getByRole('button',{name:'放行',exact:true}).first().waitFor()
    const id=(await page.locator('body').innerText()).match(/req-[a-f0-9]+/)[0]
    await click('放行')
    const {stdout,error}=await result
    if(error)throw error
    assert(stdout.includes(id))
    await click('关闭面板')
    await click('请求追踪')
    await page.getByText(id,{exact:true}).first().click()
    await page.getByText(/推理完成/).first().waitFor()
    console.log('PASS',id,'拦截、放行、返回正文、请求追踪')
  } finally {await browser.close()}
})()
