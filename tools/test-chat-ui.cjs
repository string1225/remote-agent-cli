const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright');

(async () => {
  const browser = await chromium.launch({headless:true, channel:process.env.PLAYWRIGHT_CHANNEL || 'msedge'});
  try {
    for (const width of [1440, 390]) {
      const page = await browser.newPage({viewport:{width, height:900}, timezoneId:'Asia/Shanghai'}), errors = [];
      page.setDefaultTimeout(5000);
      page.on('pageerror', error => errors.push(error.message));
      await page.addInitScript(() => { window.setInterval = () => 0; localStorage.setItem('remote-agent.theme','light'); });
      await page.route('https://chat-ui.test/**', route => {
        const file = new URL(route.request().url()).pathname.slice(1) || 'index.html';
        if (file.startsWith('api/')) return route.fulfill({status:401, json:{error:'please sign in'}});
        const filename = file === 'app.js' && process.env.UI_TEST_APP_SOURCE
          ? process.env.UI_TEST_APP_SOURCE : path.join('web', file);
        const contentType = file.endsWith('.css') ? 'text/css' : file.endsWith('.js') ? 'text/javascript' : 'text/html';
        return route.fulfill({contentType, body:fs.readFileSync(filename)});
      });
      await page.goto('https://chat-ui.test/');
      await page.waitForFunction(() => document.getElementById('notice').textContent === '');
      await page.evaluate(() => {
        state.user = {id:'test-user'};
        state.selected = {id:'test-client', name:'测试客户端'};
        state.services = [{id:'project', name:'remote-agent-cli', provider:'codex', workspace:'C:\\Users\\junte\\Code'}];
        state.serviceId = 'project';
        state.session = {id:'test-session', serviceId:'project', title:'会话显示验证', updatedAt:Date.parse('2026-11-04T10:00:00+08:00'), taskId:'task', taskStatus:'running'};
        state.sessions = [state.session];
        state.peer = {ws:{readyState:WebSocket.OPEN}};
        state.permissionMode = 'full';
        const started = Date.parse('2026-11-04T10:00:00+08:00');
        state.entries = [
          {seq:1, turnId:'task', role:'user', kind:'message', text:'更换到 C:\\Users\\junte\\Code', createdAt:started},
          {seq:2, turnId:'task', role:'assistant', kind:'stdout', text:'我将把后续命令的工作目录切换到 `C:\\Users\\junte\\Code`，并确认目录可用。\n\n已切换到 `C:\\Users\\junte\\Code`，后续命令将在此目录执行。'},
          {seq:3, turnId:'task', role:'system', kind:'tool', text:'$ "C:\\Users\\junte\\.cache\\codex-runtimes\\codex-primary-runtime\\dependencies\\native\\powershell\\pwsh.exe" -Command Get-Location\nPRIVATE TOOL OUTPUT'},
          {seq:4, turnId:'task', role:'system', kind:'tool', text:'PRIVATE CONTINUATION'},
        ];
        $('auth').hidden = true;
        $('app').hidden = false;
        $('prompt').value = '保留的下一条草稿';
        renderChat();
      });
      const toggle = page.locator('.run-details-toggle'), details = page.locator('.run-details');
      const timing = page.locator('.run-timing');
      assert.equal(await timing.isVisible(), false, 'unfinished output must not show a completion time');
      assert.equal(await page.locator('#send-run').isDisabled(), true);
      assert.equal(await details.isVisible(), false);
      assert.equal(await page.locator('.message.system').count(), 0);
      assert(!(await page.locator('#messages').textContent()).includes('PRIVATE'));
      await toggle.click();
      await page.mouse.move(0, 0);
      assert.equal(await toggle.getAttribute('aria-expanded'), 'true');
      assert.equal(await details.isVisible(), true);
      const layout = await page.locator('.message.assistant').evaluate(article => {
        const header = article.querySelector('.message-label'), toggle = article.querySelector('button');
        const details = article.querySelector('.run-details'), reply = article.querySelector('.message-text');
        return {
          header:header.getBoundingClientRect().toJSON(), toggle:toggle.getBoundingClientRect().toJSON(),
          details:details.getBoundingClientRect().toJSON(), reply:reply.getBoundingClientRect().toJSON(),
          labelFont:parseFloat(getComputedStyle(header).fontSize), toggleFont:parseFloat(getComputedStyle(toggle).fontSize),
          toggleColor:getComputedStyle(toggle).color, detailsColor:getComputedStyle(details).color,
          border:getComputedStyle(details).borderBottomWidth,
        };
      });
      assert(layout.toggle.x > layout.header.x, 'toggle follows the Codex label');
      assert(layout.toggle.y < layout.header.bottom && layout.toggle.bottom > layout.header.y);
      assert(layout.details.y >= layout.header.bottom);
      assert(layout.reply.y >= layout.details.bottom);
      assert(layout.toggleFont < layout.labelFont);
      assert.equal(layout.toggleColor, 'rgb(139, 150, 168)');
      assert.equal(layout.detailsColor, layout.toggleColor);
      assert.equal(layout.border, '1px');
      await page.evaluate(async () => {
        rpc = async type => {
          if (type !== 'sessions.list') throw Error('History temporarily unavailable');
          return {sessions:[{...state.session, taskStatus:'done'}], nextCursor:0};
        };
        await refreshSessions(false, true);
        renderChat();
      });
      assert.equal(await page.locator('#send-run').isEnabled(), true, 'completion restores send without navigation');
      assert.equal(await page.locator('#cancel-run').isVisible(), false);
      assert.equal(await page.locator('#prompt').inputValue(), '保留的下一条草稿');
      assert.equal(await details.isVisible(), true, 'refresh preserves expanded details');
      assert.equal(await timing.isVisible(), false, 'session metadata alone must not invent a per-turn completion time');
      await page.evaluate(() => mergeEntries([{seq:5, turnId:'task', role:'system', kind:'done', text:'', createdAt:Date.parse('2026-11-04T10:02:03+08:00')}]));
      assert.equal(await timing.textContent(), '完成于 2026/11/04 10:02:03 · 总耗时 2分3秒');
      assert.equal(await timing.isVisible(), true);
      assert.equal(await details.isVisible(), true, 'completion metadata preserves expanded details');
      const status = page.locator('.message-run-footer .workbench-status');
      assert.equal(await timing.evaluate(element=>element.parentElement.classList.contains('message-run-footer')),true);
      assert.equal(await status.evaluate(element=>element.nextElementSibling?.classList.contains('run-timing')),true,'completion metadata follows status beneath the response');
      if (process.env.UI_TEST_SCREENSHOT_DIR) {
        fs.mkdirSync(process.env.UI_TEST_SCREENSHOT_DIR, {recursive:true});
        await page.screenshot({path:path.join(process.env.UI_TEST_SCREENSHOT_DIR, `chat-${width}.png`)});
      }
      await toggle.press('Enter');
      assert.equal(await details.isVisible(), false);
      await toggle.press('Space');
      assert.equal(await details.isVisible(), true);
      // Later turns must not overwrite earlier totals, including after cached
      // history recreates the message DOM. Replies without tools still get time.
      await page.evaluate(() => {
        state.session.taskId = 'second';
        state.session.taskStatus = 'running';
        mergeEntries([
          {seq:6, turnId:'second', role:'user', kind:'message', text:'第二轮', createdAt:Date.parse('2026-11-04T11:00:00+08:00')},
          {seq:7, turnId:'second', role:'assistant', kind:'stdout', text:'已完成第二轮。'},
        ]);
      });
      assert.equal(await timing.first().textContent(), '完成于 2026/11/04 10:02:03 · 总耗时 2分3秒');
      assert.equal(await timing.nth(1).isVisible(), false);
      await page.evaluate(() => {
        mergeEntries([{seq:8, turnId:'second', role:'system', kind:'done', text:'', createdAt:Date.parse('2026-11-04T13:01:05+08:00')}]);
        state.entries = JSON.parse(JSON.stringify(state.entries));
        $('messages').replaceChildren();
        renderChat();
      });
      assert.equal(await timing.first().textContent(), '完成于 2026/11/04 10:02:03 · 总耗时 2分3秒');
      assert.equal(await timing.nth(1).textContent(), '完成于 2026/11/04 13:01:05 · 总耗时 2小时1分5秒');
      assert.equal(await timing.nth(1).isVisible(), true);

      const modelFailure = "The 'gpt-6.2-sol' model is not supported when using Codex with a ChatGPT account.";
      await page.evaluate(message => {
        const upstream = JSON.stringify({type:'error', status:400, error:{message, code:'model_not_found', subreason:'model_not_in_accessible_catalog'}});
        const frame = JSON.stringify({type:'turn.failed', error:{message:upstream}}) + '\n';
        state.session.taskId = 'model-failure';
        state.session.taskStatus = 'running';
        state.entries = [
          {seq:1, turnId:'previous', role:'user', kind:'message', text:'上一轮'},
          {seq:2, turnId:'previous', role:'system', kind:'stderr', text:JSON.stringify({type:'error', message:'Transient retry'}) + '\n'},
          {seq:3, turnId:'previous', role:'system', kind:'done', text:''},
          {seq:4, turnId:'model-failure', role:'user', kind:'message', text:'继续处理这个项目'},
          {seq:5, turnId:'model-failure', role:'system', kind:'stderr', text:'PRIVATE STDERR\n'},
          {seq:6, turnId:'model-failure', role:'system', kind:'stderr', text:JSON.stringify({type:'error', message:upstream}) + '\n'},
          {seq:7, turnId:'model-failure', role:'system', kind:'stderr', text:frame.slice(0, 85)},
          {seq:8, turnId:'model-failure', role:'system', kind:'stderr', text:frame.slice(85)},
        ];
        renderChat();
      }, modelFailure);
      const runError = page.locator('.message.system');
      assert.equal(await runError.count(), 0, 'retry and ongoing errors must not be shown as failed turns');
      await page.evaluate(() => {
        state.session.taskStatus = 'failed';
        state.session.taskError = 'exit status 1';
        mergeEntries([{seq:9, turnId:'model-failure', role:'system', kind:'error', text:'exit status 1'}]);
      });
      assert.equal(await runError.count(), 1, 'one error card per failed turn');
      assert.equal(await runError.locator('.message-text').textContent(), `HTTP 400 · model_not_found\n${modelFailure}`);
      assert.equal(await runError.locator('.message-text').isVisible(), true);
      assert.doesNotMatch(await page.locator('#messages').innerText(), /PRIVATE STDERR|Transient retry|exit status 1/);
      if (process.env.UI_TEST_FAILURE_SCREENSHOT && width === 1440) {
        const {x, y, width} = await page.locator('#chat-pane').boundingBox();
        const {y: errorY, height} = await runError.boundingBox();
        await page.screenshot({path:process.env.UI_TEST_FAILURE_SCREENSHOT, clip:{x, y, width, height:Math.ceil(errorY + height - y + 56)}});
      }
      await page.evaluate(() => {
        state.session.taskId = 'startup-failure';
        state.session.taskError = 'Codex CLI 无法启动';
        mergeEntries([{seq:10, turnId:'startup-failure', role:'user', kind:'message', text:'再次发送'}]);
      });
      assert.equal(await runError.count(), 2);
      assert.equal(await runError.last().locator('.message-text').textContent(), 'Codex CLI 无法启动');
      await page.evaluate(() => {
        state.session.taskError = 'exit status 1';
        mergeEntries([
          {seq:11, turnId:'startup-failure', role:'system', kind:'stderr', text:'error: authentication rejected for Bearer fixture-token-only\n'},
          {seq:12, turnId:'startup-failure', role:'system', kind:'error', text:'exit status 1'},
        ]);
      });
      assert.equal(await runError.count(), 2, 'metadata and persisted errors should share a card');
      assert.equal(await runError.last().locator('.message-text').textContent(), 'authentication rejected for [凭据已隐藏]');
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width, 'no horizontal overflow');
      assert.deepEqual(errors, []);
      await page.close();
    }
    console.log('PASS: desktop/mobile chat, persisted timing, keyboard details, send recovery, private tool output, and actionable Codex errors');
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
