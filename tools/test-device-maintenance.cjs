const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright');

(async () => {
  const browser = await chromium.launch({ headless: true, channel: process.env.PLAYWRIGHT_CHANNEL || 'msedge' });
  let page;
  try {
    page = await browser.newPage({ viewport: { width: 1100, height: 800 } });
    page.setDefaultTimeout(6000);
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    await page.route('https://maintenance.test/**', route => route.fulfill({ contentType: 'text/html', body: '<!doctype html><html><head></head><body><div id="device-menu"><button id="device-menu-delete">删除</button></div><p id="enroll-command-note"></p></body></html>' }));
    await page.goto('https://maintenance.test/');
    await page.evaluate(() => {
      window.$ = id => document.getElementById(id);
      window.node = (tag, text, className) => { const element = document.createElement(tag); if (text !== undefined) element.textContent = text; if (className) element.className = className; return element; };
      window.state = {};
      window.basePath = '';
      window.showInstallCommands = () => {};
      window.fixture = { requests: [], loseAck: true, completed: false, operation: null };
      window.WebSocket = class {
        static OPEN = 1;
        constructor() { this.readyState = 1; setTimeout(() => this.onmessage?.({ data: JSON.stringify({ type: 'ready', transport: 'relay-v1' }) }), 5); }
        send(raw) {
          const message = JSON.parse(raw), request = message.request;
          if (!request) return;
          let data;
          if (request.type === 'services.list') data = { remoteMaintenance: true, remoteClientUpdate: true, clientVersion: 'fixture-old', providers: {} };
          if (request.type === 'maintenance.start') {
            fixture.requests.push(request.body.requestId);
            fixture.operation ||= { id: 'operation', requestId: request.body.requestId, kind: 'codex', status: 'running', stage: 'download', message: '正在下载官方 Codex CLI', downloaded: 1024, total: 4096 };
            if (fixture.loseAck) { fixture.loseAck = false; this.close(); return; }
            data = fixture.operation;
          }
          if (request.type === 'maintenance.status') {
            if (fixture.completed && fixture.operation) fixture.operation = { ...fixture.operation, status: 'succeeded', stage: 'complete', message: 'Codex CLI 更新完成', afterVersion: '1.2.3' };
            data = fixture.operation || {};
          }
          setTimeout(() => {
            if (request.type === 'services.list') {
              const encoded = btoa(String.fromCharCode(...new TextEncoder().encode(JSON.stringify(data))));
              this.onmessage?.({ data: JSON.stringify({ type: 'event', event: { id: request.id, type: 'chunk', data: encoded } }) });
              data = { chunked: true };
            }
            this.onmessage?.({ data: JSON.stringify({ type: 'event', event: { id: request.id, type: 'result', data } }) });
          }, 5);
        }
        close() { this.readyState = 3; this.onclose?.(); }
      };
    });
    await page.addStyleTag({ path: path.resolve('web/style.css') });
    await page.addStyleTag({ path: path.resolve('web/workspace.css') });
    await page.addStyleTag({ path: path.resolve('web/maintenance.css') });
    await page.addStyleTag({ path: path.resolve('web/theme.css') });
    await page.addScriptTag({ path: path.resolve('web/device-maintenance.js') });
    const device = { id: 'target-device', name: '测试电脑', os: 'windows', online: true };
    await page.evaluate(d => prepareMaintenanceMenu({ ...d, online: false }), device);
    assert.equal(await page.locator('#device-menu-maintenance').isDisabled(), true);
    await page.evaluate(d => prepareMaintenanceMenu(d, { id: 'project' }), device);
    assert.equal(await page.locator('#device-menu-maintenance').isHidden(), true);
    for (const os of ['darwin', 'linux']) {
      await page.evaluate(d => { prepareMaintenanceMenu(d); document.getElementById("device-menu").hidden=false; }, { ...device, os, id: os + '-client' });
      await page.locator('#device-menu-maintenance').click();
      const update = page.getByRole('menuitem', { name: '更新客户端', exact: true });
      assert.equal(await update.isEnabled(), true, os + ' update is disabled');
      await update.click();
      await page.waitForFunction(() => !$('maintenance-start').disabled);
      assert.match(await page.locator('#maintenance-target').innerText(), new RegExp(os));
      await page.locator('#maintenance-close').click();
    }
    await page.evaluate(d => { prepareMaintenanceMenu(d); document.getElementById("device-menu").hidden=false; }, device);
    await page.locator('#device-menu-maintenance').click();
    assert.equal(await page.getByRole('menu', { name: '客户端更新与工具' }).isVisible(), true);
    await page.getByRole('menuitem', { name: '安装／更新 Codex CLI' }).click();
    assert.match(await page.locator('#maintenance-target').innerText(), /target-device/);
    await page.locator('#maintenance-start').click();
    await page.waitForFunction(() => $('maintenance-message').textContent.includes('重试会核对同一请求'));
    await page.locator('#maintenance-start').click();
    await page.waitForFunction(() => $('maintenance-progress').value === 0.25);
    assert.equal(await page.locator('#maintenance-start').isDisabled(), true);
    assert.equal(await page.evaluate(() => fixture.requests.length === 2 && fixture.requests[0] === fixture.requests[1]), true, 'lost acknowledgement duplicated installation request');
    await page.locator('#maintenance-close').click();
    await page.evaluate(d => openDeviceMaintenance(d, 'codex'), device);
    await page.waitForFunction(() => $('maintenance-progress').value === 0.25 && !$('maintenance-progress').hidden);
    await page.evaluate(() => { fixture.completed = true; });
    await page.waitForFunction(() => $('maintenance-version').textContent.includes('1.2.3'));
    assert.equal(await page.locator('#maintenance-start').isEnabled(), true);
    await page.locator('#maintenance-close').click();
    const responseBody = '该域名被安全策略拦截。\n请查看域名拦截记录后重试。';
    await page.evaluate(body => {
      document.documentElement.dataset.theme = 'dark';
      fixture.completed = false;
      fixture.operation = {
        id: 'failed-operation', kind: 'codex', status: 'failed', stage: 'error', failedStage: 'release',
        message: 'Codex release metadata returned HTTP 403',
        httpResponse: { statusCode: 403, url: 'https://codex.example.test/agents/install/codex-release', body },
      };
    }, responseBody);
    const mac = { ...device, id: 'mac-fixture', name: '测试 Mac', os: 'darwin' };
    await page.evaluate(d => openDeviceMaintenance(d, 'codex'), mac);
    const details = page.locator('#maintenance-response');
    const body = page.locator('#maintenance-response-body');
    await details.waitFor();
    assert.equal(await body.isHidden(), true);
    assert.equal(await page.locator('.maintenance-steps .failed').innerText(), '准备');
    assert.equal(await page.locator('.maintenance-steps .done').count(), 0);
    await details.locator('summary').click();
    assert.equal(await page.locator('#maintenance-response-status').innerText(), '403');
    assert.equal(await page.locator('#maintenance-response-url').innerText(), 'https://codex.example.test/agents/install/codex-release');
    assert.equal(await body.innerText(), responseBody);
    if (process.env.MAINTENANCE_SCREENSHOT) {
      await page.locator('#device-maintenance-dialog').screenshot({ path: process.env.MAINTENANCE_SCREENSHOT });
    }
    await page.locator('#maintenance-close').click();
    await page.evaluate(() => { fixture.operation.httpResponse.body = '<img src=x onerror="window.responseExecuted=true">'; });
    await page.evaluate(d => openDeviceMaintenance(d, 'codex'), mac);
    await details.waitFor();
    assert.equal(await body.isHidden(), true);
    await details.locator('summary').click();
    assert.match(await body.innerText(), /^<img/);
    assert.equal(await body.locator('img').count(), 0);
    await page.locator('#maintenance-close').click();
    await page.evaluate(() => { delete fixture.operation.httpResponse; delete fixture.operation.failedStage; });
    await page.evaluate(d => openDeviceMaintenance(d, 'codex'), mac);
    await page.waitForFunction(() => $('maintenance-message').textContent.includes('HTTP 403'));
    assert.equal(await details.isHidden(), true);
    await page.locator('#maintenance-close').click();
    await page.evaluate(() => showInstallCommands({ repair: true, agent: { id: 'target-device', name: '目标电脑', hostname: 'old-host' }, windows: 'remote-agent connect --client-id target-device' }));
    assert.match(await page.locator('#repair-target-client').innerText(), /target-device.*old-host/);
    assert.match(await page.locator('#enroll-command-note').innerText(), /BIND/);
    await page.evaluate(() => showInstallCommands({ agent: { id: 'new-client' } }));
    assert.equal(await page.locator('#repair-target-client').count(), 0);
    assert.deepEqual(errors, []);
    console.log('PASS: maintenance controls, lost-ack idempotency, download progress, reopen, and safe expandable HTTP failure details');
  } catch (error) {
    if (page) console.error(await page.locator('#device-maintenance-dialog').innerText());
    throw error;
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
