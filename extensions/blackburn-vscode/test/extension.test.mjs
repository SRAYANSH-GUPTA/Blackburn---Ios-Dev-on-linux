import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, writeFileSync, existsSync, readdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import childProcess from 'node:child_process';
import { Script } from 'node:vm';
import { EventEmitter } from 'node:events';
import { createRequire, syncBuiltinESMExports } from 'node:module';
import { stripTypeScriptTypes } from 'node:module';
const root = fileURLToPath(new URL('../', import.meta.url));
const read = path => readFileSync(root + path, 'utf8');
const moduleUrl = code => 'data:text/javascript;base64,' + Buffer.from(code).toString('base64');
const cliSource = stripTypeScriptTypes(read('src/blackburnCli.ts'), { mode: 'strip' });
const cliUrl = moduleUrl(cliSource);
const cli = await import(cliUrl);
const htmlSource = stripTypeScriptTypes(read('src/webviewHtml.ts'), { mode: 'strip' }).replaceAll("'./blackburnCli'", JSON.stringify(cliUrl));
const htmlUrl = moduleUrl(htmlSource);
const { renderXcodeWebviewHtml } = await import(htmlUrl);
const manifest = JSON.parse(read('package.json'));
const nonce = 'c0ffee0123456789';
const html = renderXcodeWebviewHtml(nonce, 'general', '</script><img src=x onerror=alert(1)>');

async function workspaceHarness() {
  const mockUrl = moduleUrl(`
    export { buildActionArgs, parseJsonOutput } from ${JSON.stringify(cliUrl)};
    export const state = { calls: [], commands: new Map(), patterns: [], files: [], notices: [], info: {}, mode: undefined, liveOpen: [], liveStopped: 0, liveRunning: false };
    const disposable = () => ({ dispose() {} });
    export class EventEmitter { event = () => disposable(); fire() {} dispose() {} }
    export class TreeItem { constructor(label) { this.label = label; } }
    export class ThemeIcon { constructor(id) { this.id = id; } }
    export class RelativePattern { constructor(base, pattern) { this.pattern = pattern; } }
    export const workspace = {
      isTrusted: true, workspaceFolders: [{ uri: { fsPath: '/project' } }],
      getConfiguration: () => ({ get: (key, fallback) => key === 'defaultMode' ? state.mode ?? fallback : fallback }),
      findFiles: async pattern => { state.patterns.push(pattern.pattern); return state.files.includes(pattern.pattern) ? [{}] : []; },
      onDidChangeWorkspaceFolders: disposable, onDidChangeConfiguration: disposable
    };
    export const commands = { registerCommand: (id, fn) => { state.commands.set(id, fn); return disposable(); } };
    export const window = {
      createOutputChannel: () => ({ ...disposable(), show() {} }), registerTreeDataProvider: disposable,
      createStatusBarItem: () => ({ ...disposable(), show() {} }),
      showErrorMessage: message => { throw new Error(message); },
      createWebviewPanel: () => {
        const disposeHandlers = [];
        return {
          webview: { html: '', onDidReceiveMessage: fn => { state.receive = fn; return disposable(); }, postMessage: async msg => { state.messages ??= []; state.messages.push(msg); return true; } },
          onDidDispose: fn => { disposeHandlers.push(fn); return disposable(); },
          reveal() {},
          dispose() { while (disposeHandlers.length) disposeHandlers.pop()(); }
        };
      }
    };
    export const StatusBarAlignment = { Left: 1 };
    export const ViewColumn = { One: 1, Beside: 2 };
    export class BlackburnCli {
      async run(args) { if (args[0] === "down") { state.stoppedBeforeDown = state.liveStopped > 0 && !state.liveRunning; } state.calls.push(args); if (state.run) return state.run(args); return JSON.stringify(state.info); }
      dispose() {}
    }
    export class XcodePanel { static notice(text) { state.notices.push(text); } static progress() {} static close() {} static sync() {} }
    export class LivePreviewPanel {
      static isRunning() { return state.liveRunning; }
      static open(_cli, dir, mode, _refresh, waitForLifecycle) { state.waitForLifecycle = waitForLifecycle; state.liveRunning = true; state.liveOpen.push({ dir, mode }); }
      static stop() { state.liveRunning = false; state.liveStopped++; }
      static close() { state.liveRunning = false; }
    }
  ` + `\n// ${Math.random()}`);
  const mock = await import(mockUrl);
  const livePreviewUrl = moduleUrl(stripTypeScriptTypes(read('src/livePreviewPanel.ts'), { mode: 'strip' })
    .replaceAll("'vscode'", JSON.stringify(mockUrl)).replaceAll("'./blackburnCli'", JSON.stringify(cliUrl))
    .replaceAll("'./webviewHtml'", JSON.stringify(htmlUrl)));
  const livePreview = await import(livePreviewUrl);
  const sidebarUrl = moduleUrl(stripTypeScriptTypes(read('src/sidebarProviders.ts'), { mode: 'strip' })
    .replaceAll("'vscode'", JSON.stringify(mockUrl)).replaceAll("'./blackburnCli'", JSON.stringify(cliUrl)));
  const providers = await import(sidebarUrl);
  const extensionUrl = moduleUrl(stripTypeScriptTypes(read('src/extension.ts'), { mode: 'strip' })
    .replaceAll("'vscode'", JSON.stringify(mockUrl)).replaceAll("'./blackburnCli'", JSON.stringify(mockUrl))
    .replaceAll("'./livePreviewPanel'", JSON.stringify(mockUrl))
    .replaceAll("'./sidebarProviders'", JSON.stringify(sidebarUrl)).replaceAll("'./xcodePanel'", JSON.stringify(mockUrl))
    .replaceAll("'./webviewHtml'", JSON.stringify(htmlUrl)));
  const extension = await import(extensionUrl);
  extension.activate({ subscriptions: [] });
  return { ...mock, ...providers, ...livePreview };
}

test('SwiftPM project paths have a readable sidebar row and native IDE setup', async () => {
  const { state, ProjectTreeProvider } = await workspaceHarness();
  state.info = { Name: 'MyApp', SwiftPM: '/project/MyApp.swiftpm' };
  const rows = await new ProjectTreeProvider({ run: async () => JSON.stringify(state.info) }, () => '/project').getChildren();
  assert.equal(rows[1].label, 'Swift Playgrounds App (.swiftpm)');
  assert.equal(rows[1].description, '/project/MyApp.swiftpm');
  state.files = ['**/*.swiftpm/Package.swift'];
  await state.commands.get('blackburn.generateIdeConfig')();
  assert.ok(state.patterns.includes('**/*.swiftpm/Package.swift'));
  assert.deepEqual(state.calls, [['ide', 'config', '--dir=/project', '--mode=local'], cli.buildActionArgs('lsp', {}, '/project')]);
});

test('SwiftPM detection preserves Flutter and React Native IDE routing', async () => {
  for (const manifest of ['pubspec.yaml', 'package.json']) {
    const { state } = await workspaceHarness();
    state.files = ['**/*.swiftpm/Package.swift', manifest];
    await state.commands.get('blackburn.generateIdeConfig')();
    assert.equal(state.calls.length, 1);
  }
});

test('empty folders offer project creation while existing projects and errors keep metadata', async () => {
  const { ProjectTreeProvider } = await workspaceHarness();
  const rowsFor = info => new ProjectTreeProvider({ run: async () => JSON.stringify(info) }, () => '/project').getChildren();
  const rows = await rowsFor({ Name: 'Empty', Framework: 'native' });
  assert.deepEqual(rows.map(row => row.label), ['New iOS Project (Empty Folder)']);
  assert.equal(rows[0].command.command, 'blackburn.openSection');
  assert.deepEqual(rows[0].command.arguments, ['general']);
  for (const key of ['ProjectYML', 'Xcodeproj', 'Workspace', 'SwiftPM', 'BundleID']) {
    assert.notEqual((await rowsFor({ [key]: 'configured' }))[0].label, rows[0].label);
  }
  const failed = await new ProjectTreeProvider({ run: async () => { throw new Error('Unavailable'); } }, () => '/project').getChildren();
  assert.match(failed[0].description, /Unavailable/);
});

test('tool versions strip ANSI colors, blank lines and notices, and bound long descriptions', async () => {
  const { ToolchainTreeProvider } = await workspaceHarness();
  const info = { guest: [
    { name: 'swift', ok: true, version: '\u001b[32m\n  Apple Swift 6.2\u001b[0m\r\nExtra notice' },
    { name: 'xcodegen', ok: true, version: 'v'.repeat(200) },
    { name: 'empty', ok: true, version: '\u001b[0m\n  ' },
    { name: 'missing', ok: false, detail: '\u001b[31mNot installed\u001b[0m\nHelp text' }
  ] };
  const rows = await new ToolchainTreeProvider({ run: async () => JSON.stringify(info) }, () => '/project').getChildren();
  assert.deepEqual(rows.slice(1, 5).map(row => row.description), ['Apple Swift 6.2', 'v'.repeat(120), 'Available', 'Not installed']);
});

test('build and run defaults to Native Wayland and keeps explicit headless mode', async () => {
  for (const mode of [undefined, 'headless']) {
    const { state } = await workspaceHarness();
    state.mode = mode;
    await state.commands.get('blackburn.buildAndRun')();
    assert.deepEqual(state.calls, [
      ['up', '--mode=' + (mode ?? 'local'), '--wait=simulator'],
      ['build', '--target=simulator', '--dir=/project']
    ]);
    assert.match(state.notices.at(-1), mode ? /Headless simulator is ready/ : /Native Wayland simulator is ready/);
  }
});

test('manifest identity, zero runtime dependencies, commands and four views', () => {
  assert.equal(manifest.name, 'blackburn-ios'); assert.equal(manifest.displayName, 'Blackburn iOS (Xcode Workspace)');
  assert.equal(manifest.version, '0.1.0'); assert.equal(manifest.publisher, 'blackburn'); assert.equal(manifest.engines.vscode, '^1.90.0');
  assert.equal(Object.keys(manifest.dependencies ?? {}).length, 0);
  assert.deepEqual(Object.keys(manifest.devDependencies).sort(), ['@types/node', '@types/vscode', 'typescript']);
  const commands = new Set(manifest.contributes.commands.map(c => c.command));
  for (const name of ['openWorkspace', 'launchWaylandSimulator', 'startLivePreview', 'stopLivePreview', 'startHeadless', 'stopVm', 'buildAndRun', 'runTests', 'generateIdeConfig', 'openSection', 'refresh']) assert.ok(commands.has('blackburn.' + name));
  for (const menu of Object.values(manifest.contributes.menus)) for (const entry of menu) assert.ok(commands.has(entry.command));
  assert.ok(manifest.contributes.menus['editor/title'].some(e => e.command === 'blackburn.startLivePreview' && e.when.includes('.swift')));
  assert.deepEqual(manifest.contributes.views['blackburn-ios'].map(v => v.id), ['blackburn.projectView', 'blackburn.simulatorView', 'blackburn.signingView', 'blackburn.toolchainView']);
  const icon = manifest.contributes.viewsContainers.activitybar[0].icon;
  assert.ok(existsSync(root + icon)); assert.match(read(icon), /viewBox="0 0 24 24"/);
  assert.deepEqual(manifest.contributes.configuration.properties['blackburn.defaultMode'].enum, ['local', 'headless']);
  assert.equal(manifest.contributes.configuration.properties['blackburn.defaultMode'].default, 'local');
  assert.equal(manifest.contributes.configuration.properties['blackburn.binaryPath'].default, 'blackburn');
});

test('strict nonce CSP, escaped input, theme integration and no browser viewers', () => {
  assert.ok(html.includes(`default-src 'none'; style-src 'unsafe-inline'; script-src 'nonce-${nonce}'`));
  assert.ok(html.includes(`<script nonce="${nonce}">`));
  assert.doesNotMatch(html, /:608[23]|<iframe|<img|onclick=|\bfetch\(/);
  assert.match(html, /&lt;\/script&gt;&lt;img/);
  for (const token of ['--vscode-editor-background', '--vscode-sideBar-background', '--vscode-panel-border', '--vscode-button-background', 'SF Pro Text']) assert.ok(html.includes(token));
  assert.throws(() => renderXcodeWebviewHtml('bad"nonce', 'general', '.'), /nonce/);
  assert.ok(renderXcodeWebviewHtml(nonce, '__proto__', '.').includes('id="section-general"'));
});

test('rendered HTML has unique IDs, balanced tags and labelled fields', () => {
  const ids = [...html.matchAll(/\bid="([^"]+)"/g)].map(m => m[1]);
  assert.equal(new Set(ids).size, ids.length);
  const voids = new Set(['meta', 'input', 'br', 'hr', 'link', 'img']);
  const stack = [];
  const markup = html.replace(/<(script|style)\b[^>]*>[\s\S]*?<\/\1>/g, '');
  for (const tag of markup.matchAll(/<(\/?)([a-zA-Z][\w-]*)\b[^>]*>/g)) {
    const name = tag[2].toLowerCase(); if (voids.has(name)) continue;
    if (tag[1]) assert.equal(stack.pop(), name, 'unbalanced ' + name); else stack.push(name);
  }
  assert.deepEqual(stack, []);
  for (const match of html.matchAll(/<(?:input|select|textarea)\b[^>]*id="([^"]+)"/g)) assert.ok(html.includes(`for="${match[1]}"`));
  for (const id of Object.keys(cli.actions)) assert.ok(html.includes(`data-action="${id}"`));
});

test('webview inline JavaScript syntax is valid', () => {
  const script = html.match(/<script nonce="[^"]+">([\s\S]*?)<\/script>/)[1];
  assert.doesNotThrow(() => new Script(script));
  assert.doesNotMatch(script, /innerHTML|eval\(|new Function/);
});

test('all six TypeScript modules parse cleanly', () => {
  const files = readdirSync(root + 'src').filter(p => p.endsWith('.ts'));
  assert.equal(files.length, 6);
  for (const file of files) {
    assert.doesNotThrow(() => stripTypeScriptTypes(read('src/' + file), { mode: 'strip' }), file);
  }
  assert.equal(JSON.parse(read('tsconfig.json')).compilerOptions.strict, true);
});

test('strict TypeScript check when development dependencies are available', t => {
  const compiler = root + 'node_modules/typescript/lib/tsc.js';
  if (!existsSync(compiler)) { t.skip('Run npm install and npm run compile on the host for strict type checking'); return; }
  const ts = createRequire(import.meta.url)('../node_modules/typescript');
  const config = ts.readConfigFile(root + 'tsconfig.json', ts.sys.readFile);
  const parsed = ts.parseJsonConfigFileContent(config.config, ts.sys, root, {}, root + 'tsconfig.json');
  const program = ts.createProgram(parsed.fileNames, { ...parsed.options, noEmit: true });
  const diagnostics = ts.getPreEmitDiagnostics(program);
  assert.equal(diagnostics.length, 0, ts.formatDiagnosticsWithColorAndContext(diagnostics, { getCanonicalFileName: f => f, getCurrentDirectory: () => root, getNewLine: () => '\n' }));
});

test('project and deployment builders use real flag names and positional IPA paths', () => {
  const dir = '/a folder/$(touch unsafe)';
  assert.deepEqual(cli.buildProjectArgs('projectGenerate', {}, dir), ['project', 'generate', '--sync-back', '--dir=' + dir, '--json']);
  assert.deepEqual(cli.buildProjectArgs('spmAdd', { '$name': 'Kit', url: 'https://host/a.git', version: 'from:1.0.0', product: 'Kit' }), ['project', 'spm', 'add', '--dir=.', '--json', '--url=https://host/a.git', '--version=from:1.0.0', '--product=Kit', 'Kit']);
  assert.deepEqual(cli.buildDeployArgs('validate', { '$path': '/tmp/my app.ipa', offline: true }), ['deploy', 'validate', '--json', '--offline=true', '/tmp/my app.ipa']);
  assert.deepEqual(cli.buildToolchainArgs('toolchainSync'), ['toolchain', 'sync', '--apple-tools', '--json']);
  assert.deepEqual(cli.buildSimEnvArgs('simLocation', { lat: '-33.8', lon: '151.2' }), ['sim', 'location', '--op=set', '--dir=.', '--json', '--lat=-33.8', '--lon=151.2']);
  assert.deepEqual(cli.buildSimEnvArgs('simShot', { '$path': '/tmp/shot.png' }), ['sim', 'shot', '/tmp/shot.png']);
  assert.ok(!cli.buildActionArgs('logs').includes('--json'));
});

test('builders reject untrusted actions, unknown flags, wrong types and missing confirmation', () => {
  for (const id of ['__proto__', 'constructor', 'shell']) assert.throws(() => cli.buildActionArgs(id));
  assert.throws(() => cli.buildActionArgs('projectInfo', { shell: true }), /Unknown field/);
  assert.throws(() => cli.buildActionArgs('simAppearance', { appearance: 'evil' }), /Invalid selection/);
  assert.throws(() => cli.buildActionArgs('simPush', { 'bundle-id': {} }), /required|type/);
  assert.throws(() => cli.buildDeployArgs('submit', { 'app-id': '1', 'version-id': '2' }), /confirmation/);
  assert.throws(() => cli.buildDeployArgs('validate', { '$path': '--evil' }), /Positional/);
  assert.throws(() => cli.buildProjectArgs('projectInfo', { bad: 'x' }));
  assert.throws(() => cli.buildProjectArgs('simPaste'));
  assert.ok(cli.buildDeployArgs('submit', { 'app-id': '1', 'version-id': '2', '@confirm': true }).every(a => !a.includes('confirm')));
});

test('JSON parser preserves actual CLI field casing', () => {
  assert.equal(cli.parseJsonOutput(' \n{"BundleID":"com.app","Framework":"native"} ').BundleID, 'com.app');
  assert.equal(cli.parseJsonOutput('{"vm_state":"running","leased_simulator":"ABC"}').leased_simulator, 'ABC');
  assert.throws(() => cli.parseJsonOutput('progress\n{}'));
});

test('secret redaction handles JSON, environment assignments, bearer tokens and private keys', () => {
  const input = '{"password":"a b", "key_path":"/private/key.p8", "token":"abc"}\nBLACKBURN_P12_PASSWORD=foo\nAuthorization: Bearer secret\n-----BEGIN PRIVATE KEY-----\nbase64\n-----END PRIVATE KEY-----\ncustom-secret';
  const result = cli.redactSecrets(input, ['custom-secret']);
  for (const secret of ['a b', '/private/key.p8', 'abc', '=foo', 'Bearer secret', 'base64', 'custom-secret']) assert.ok(!result.includes(secret), secret);
  assert.deepEqual(JSON.parse(cli.redactSecrets('{"key_id":"K","configured":true}')), { key_id: '[REDACTED]', configured: true });
  assert.equal(cli.redactSecrets('normal build output'), 'normal build output');
});

test('execFile streams safely, redacts split secrets, reports failures and never uses a shell', async t => {
  const calls = [];
  const fake = t.mock.method(childProcess, 'execFile', (binary, args, options, callback) => {
    calls.push({ binary, args, options });
    const child = { stdout: new EventEmitter(), stderr: new EventEmitter(), stdin: { end() {} }, kill() {} };
    queueMicrotask(() => {
      if (args[0] === 'fail') { callback(new Error('token=secret'), ''); return; }
      child.stdout.emit('data', 'token=sec'); child.stdout.emit('data', 'ret\n' + args[0] + '\n');
      child.stdout.emit('data', '-----BEGIN PRIVATE KEY-----\nbase');
      child.stdout.emit('data', '64\n-----END PRIVATE KEY-----\n');
      callback(null, 'token=secret\n' + args[0] + '\n');
    });
    return child;
  });
  syncBuiltinESMExports();
  try {
    let output = '', progress = '';
    const runner = new cli.BlackburnCli(() => '/path with spaces/blackburn', { append: s => { output += s; } }, s => { progress += s; });
    const argument = '$(echo injected); spaces';
    const result = await runner.run([argument], root, { TEST_SECRET: 'secret' });
    assert.ok(result.includes(argument)); assert.ok(output.includes(argument)); assert.equal(output, progress);
    assert.ok(!result.includes('secret')); assert.ok(!output.includes('base64')); assert.ok(!output.includes('token=secret'));
    assert.deepEqual(calls[0].args, [argument]); assert.equal(calls[0].binary, '/path with spaces/blackburn');
    assert.ok(!calls[0].options.shell); assert.equal(calls[0].options.env.TEST_SECRET, 'secret');
    await assert.rejects(runner.run(['fail'], root), /REDACTED/);
    runner.dispose();
  } finally { fake.mock.restore(); syncBuiltinESMExports(); }
  assert.doesNotMatch(read('src/blackburnCli.ts'), /shell\s*:\s*true|exec\(/);
});

test('all catalog CLI flags exist in the inspected Go parsers', () => {
  // Read-only contract check; no Blackburn command or VM operation is executed.
  const goDir = root + '../../internal/cli/';
  if (!existsSync(goDir)) return;
  const files = { project: ['project.go', 'project_ext.go'], sim: ['sim_power.go'], deploy: ['deploy.go'], signing: ['deploy.go'], toolchain: ['toolchain.go'], crash: ['diagnostics.go'], logs: ['project.go'], lsp: ['devx.go'], debug: ['devx.go'], kmp: ['ecosystem.go'], device: ['ecosystem.go'], ci: ['ecosystem.go'], rn: ['rn.go'], doctor: ['cli.go'] };
  for (const [id, a] of Object.entries(cli.actions)) {
    const source = files[a.command[0]].map(f => readFileSync(goDir + f, 'utf8')).join('\n');
    const allowed = new Set([...source.matchAll(/f\.(?:String|Bool|Int|Float64|Duration)Var\([^\n]*?,\s*"([\w-]+)"/g)].map(m => m[1]));
    for (const flag of [...a.fields.filter(f => !f.name.startsWith('$') && !f.name.startsWith('@')).map(f => f.name), ...(a.fixed ?? []).map(f => f.slice(2).split('=')[0]), ...(a.dir ? ['dir'] : []), ...(a.json ? ['json'] : [])]) assert.ok(allowed.has(flag), id + ': unknown flag ' + flag);
  }
});

test('live UI preview canvas HTML obeys CSP, balances tags, and sidebar/commands wire start & stop', async () => {
  const { renderLivePreviewHtml, state, ProjectTreeProvider, SimulatorTreeProvider } = await workspaceHarness();
  const liveHtml = renderLivePreviewHtml(nonce, '</script><img src=x onerror=alert(1)>');
  assert.ok(liveHtml.includes(`default-src 'none'; img-src data:; style-src 'unsafe-inline'; script-src 'nonce-${nonce}'`));
  assert.ok(liveHtml.includes(`<script nonce="${nonce}">`));
  assert.doesNotMatch(liveHtml, /:608[23]|<iframe|onclick=|\bfetch\(/);
  assert.match(liveHtml, /&lt;\/script&gt;&lt;img/);
  const ids = [...liveHtml.matchAll(/\bid="([^"]+)"/g)].map(m => m[1]);
  assert.equal(new Set(ids).size, ids.length);
  const voids = new Set(['meta', 'input', 'br', 'hr', 'link', 'img']);
  const stack = [];
  const markup = liveHtml.replace(/<(script|style)\b[^>]*>[\s\S]*?<\/\1>/g, '');
  for (const tag of markup.matchAll(/<(\/?)([a-zA-Z][\w-]*)\b[^>]*>/g)) {
    const name = tag[2].toLowerCase(); if (voids.has(name)) continue;
    if (tag[1]) assert.equal(stack.pop(), name, 'unbalanced ' + name); else stack.push(name);
  }
  assert.deepEqual(stack, []);
  const liveScript = liveHtml.match(/<script nonce="[^"]+">([\s\S]*?)<\/script>/)[1];
  assert.doesNotThrow(() => new Script(liveScript));
  assert.doesNotMatch(liveScript, /innerHTML|eval\(|new Function/);
  assert.throws(() => renderLivePreviewHtml('bad"nonce', '.'), /nonce/);

  await state.commands.get('blackburn.startLivePreview')();
  assert.deepEqual(state.liveOpen, [{ dir: '/project', mode: 'local' }]);
  let simRows = await new SimulatorTreeProvider({ run: async () => '{}' }, () => '/project', () => true).getChildren();
  assert.ok(simRows.some(r => r.label === 'Live UI Preview (Running)' && r.command.command === 'blackburn.stopLivePreview'));
  await state.commands.get('blackburn.stopLivePreview')();
  assert.equal(state.liveStopped, 1);
  const projRows = await new ProjectTreeProvider({ run: async () => '{"SwiftPM":"/project/App.swiftpm"}' }, () => '/project', () => false).getChildren();
  assert.ok(projRows.some(r => r.label === 'Live UI Preview (Canvas)' && r.command.command === 'blackburn.startLivePreview'));
});

test('LivePreviewPanel reuses running headless VM and leases simulator when needed', async () => {
  const { LivePreviewPanel } = await workspaceHarness();
  const cases = [
    {
      name: 'already-running headless VM with SIM_READY and leased simulator',
      openMode: 'local',
      status: { vm_state: 'running', running_mode: 'headless', stage: 'SIM_READY', leased_simulator: 'SIM-123', active_simulator: 'SIM-123' },
      wantRunCalls: [['status', '--json']]
    },
    {
      name: 'already-running headless VM without leased simulator',
      openMode: 'local',
      status: { vm_state: 'running', running_mode: 'headless', stage: 'GUEST_READY', leased_simulator: '' },
      wantRunCalls: [['status', '--json'], ['sim', 'up'], ['status', '--json']]
    },
    {
      name: 'stopped VM',
      openMode: 'headless',
      status: { vm_state: 'stopped' },
      wantRunCalls: [['status', '--json'], ['up', '--mode=headless', '--wait=simulator'], ['status', '--json']]
    }
  ];
  for (const tc of cases) {
    const runCalls = [];
    let streamArgs;
    let settled;
    const done = new Promise(resolve => { settled = resolve; });
    const fakeCli = {
      async run(args) {
        runCalls.push(args);
        if (args[0] === 'status') return JSON.stringify(tc.status);
        return 'SIM-123';
      },
      spawnStream(args) {
        streamArgs = args;
        settled();
        return { stop() {} };
      }
    };
    LivePreviewPanel.open(fakeCli, '/project', tc.openMode);
    await done;
    try {
      assert.deepEqual(runCalls, tc.wantRunCalls, tc.name);
      assert.equal(streamArgs[0], 'preview', tc.name);
      assert.equal(streamArgs[1], '--dir=/project', tc.name);
      if (tc.status.vm_state === 'running') {
        assert.equal(streamArgs[2], '--udid=SIM-123', tc.name);
        streamArgs = [...streamArgs.slice(0, 2), ...streamArgs.slice(3)];
      }
      assert.equal(streamArgs[2], '--json', tc.name);
      assert.equal(streamArgs[3], '--initial', tc.name);
      assert.match(streamArgs[4], /^--shot-out=.*\.png$/, tc.name);
      assert.deepEqual(streamArgs.slice(5), ['--poll=150ms', '--debounce=150ms'], tc.name);
    } finally {
      LivePreviewPanel.close();
    }
  }
});

async function waitFor(predicate) {
  for (let i = 0; i < 200; i++) {
    if (predicate()) return;
    await new Promise(resolve => setTimeout(resolve, 5));
  }
  assert.fail('Timed out waiting for preview state');
}

function deferred() {
  let resolve, reject;
  const promise = new Promise((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
}

async function previewHarness() {
  const { LivePreviewPanel, state } = await workspaceHarness();
  const streams = [], calls = [], order = [];
  let manual;
  const fakeCli = {
    async run(args) {
      calls.push(args);
      if (args[0] === 'status') return JSON.stringify({ vm_state: 'running', running_mode: 'headless', stage: 'SIM_READY', leased_simulator: 'SIM-123', active_simulator: 'SIM-123' });
      if (args[0] === 'preview') {
        assert.ok(streams.every(s => s.exited), 'watcher must exit before manual build');
        order.push('manual');
        if (manual) await manual.promise;
        writeFileSync(args.find(a => a.startsWith('--shot-out=')).slice('--shot-out='.length), 'manual-png');
      }
      return '{}';
    },
    spawnStream(args, _dir, onLine, onExit) {
      assert.ok(streams.every(s => s.exited), 'watchers must not overlap');
      const stream = {
        args, onLine, stopped: false, exited: false,
        stop() { this.stopped = true; order.push('stop'); },
        exit() { this.exited = true; order.push('exit'); onExit(0, null); }
      };
      streams.push(stream);
      order.push('watch');
      return stream;
    }
  };
  LivePreviewPanel.open(fakeCli, '/project');
  await waitFor(() => streams.length === 1);
  writeFileSync(streams[0].args.find(a => a.startsWith('--shot-out=')).slice('--shot-out='.length), 'png');
  return { LivePreviewPanel, state, streams, calls, order, holdManual() { manual = deferred(); return manual; } };
}

test('LivePreviewPanel formats hot reload/rebuild frames and preserves metadata on ready replay', async () => {
  const h = await previewHarness();
  try {
    const cases = [
      { event: { Mode: 'hot-reload', DurationMs: 150, ReboundSymbols: 3, Changed: ['View.swift'] }, text: 'Hot Reload (headless) · 150ms', meta: '⚡ Hot reloaded (3 symbols) from: View.swift' },
      { event: { Mode: 'hot-reload', DurationMs: 1250, Changed: ['initial'] }, text: 'Hot Reload (headless) · 1.3s', meta: '⚡ Hot reloaded' },
      { event: { Mode: 'hot-reload', DurationMs: 0, Changed: [] }, pattern: /^Hot Reload \(headless\) · .+$/, meta: '⚡ Hot reloaded' },
      { event: { Mode: 'rebuild', DurationMs: 2500, FallbackReason: 'structural_change', Changed: ['View.swift', 'Model.swift'] }, text: 'Rebuilt (headless) · 2.5s', meta: 'Rebuilt (structural_change): View.swift, Model.swift' },
      { event: { Mode: 'rebuild', DurationMs: 999, Changed: ['View.swift'] }, text: 'Rebuilt (headless) · 999ms', meta: undefined },
      { event: { Mode: 'rebuild', DurationMs: 1000, FallbackReason: 'runtime_unavailable', Changed: ['initial'] }, text: 'Rebuilt (headless) · 1.0s', meta: 'Rebuilt (runtime_unavailable)' },
      { event: { Mode: 'rebuild', Changed: [] }, pattern: /^Live \(headless\) · .+$/, meta: undefined },
      { event: { Changed: ['View.swift'] }, pattern: /^Live \(headless\) · .+$/, meta: undefined }
    ];
    for (const tc of cases) {
      h.state.messages = [];
      h.streams[0].onLine(JSON.stringify({ Kind: 'built', ...tc.event }));
      await waitFor(() => h.state.messages.some(m => m.type === 'frame'));
      const frame = h.state.messages.find(m => m.type === 'frame');
      if (tc.text) assert.equal(frame.text, tc.text); else assert.match(frame.text, tc.pattern);
      assert.equal(frame.metaText, tc.meta);
      assert.deepEqual(frame.changed, tc.event.Changed);
      h.state.messages = [];
      h.state.receive({ type: 'ready' });
      assert.deepEqual(h.state.messages.find(m => m.type === 'frame'), frame);
    }
  } finally { h.LivePreviewPanel.close(); }
});

test('preview webview renders explicit metadata and falls back to changed files as text', async () => {
  const { renderLivePreviewHtml } = await workspaceHarness();
  const elements = new Map();
  const element = id => {
    if (!elements.has(id)) elements.set(id, { hidden: false, dataset: {}, classList: { add() {}, remove() {}, toggle() {} }, addEventListener() {} });
    return elements.get(id);
  };
  let receive;
  const source = renderLivePreviewHtml(nonce, '/project').match(/<script nonce="[^"]+">([\s\S]*?)<\/script>/)[1];
  new Script(source).runInNewContext({
    acquireVsCodeApi: () => ({ postMessage() {} }),
    document: { getElementById: element, querySelectorAll: () => [] },
    window: { addEventListener: (_event, fn) => { receive = fn; } }
  });
  for (const [msg, expected] of [
    [{ metaText: '⚡ Hot reloaded <View>', changed: ['View.swift'] }, '⚡ Hot reloaded <View>'],
    [{ changed: ['initial', 'View.swift'] }, 'Updated from: View.swift'],
    [{ metaText: '', changed: ['View.swift'] }, ''],
    [{ changed: [] }, '']
  ]) {
    receive({ data: { type: 'frame', ...msg } });
    assert.equal(element('preview-meta').textContent, expected);
  }
});

test('manual rebuild waits for watcher exit, disables hot reload and resumes after publishing', async () => {
  const h = await previewHarness();
  const manual = h.holdManual();
  try {
    h.state.receive({ type: 'rebuild' });
    assert.equal(h.streams[0].stopped, true);
    assert.equal(h.calls.some(a => a[0] === 'preview'), false);
    h.streams[0].exit();
    await waitFor(() => h.calls.some(a => a[0] === 'preview'));
    const args = h.calls.find(a => a[0] === 'preview');
    assert.deepEqual(args, ['preview', '--dir=/project', '--udid=SIM-123', '--once', '--hot-reload=false', '--json', h.streams[0].args.find(a => a.startsWith('--shot-out='))]);
    for (const type of ['rebuild', 'snapshot', 'appearance', 'start']) h.state.receive({ type, value: 'dark' });
    assert.equal(h.calls.filter(a => a[0] === 'preview').length, 1);
    assert.equal(h.calls.some(a => a[0] === 'sim'), false);
    assert.equal(h.streams.length, 1);
    manual.resolve();
    await waitFor(() => h.streams.length === 2);
    assert.ok(h.state.messages.some(m => m.type === 'frame' && m.dataUrl.endsWith(Buffer.from('manual-png').toString('base64'))));
    assert.deepEqual(h.order, ['watch', 'stop', 'exit', 'manual', 'watch']);
  } finally { manual.resolve(); h.LivePreviewPanel.close(); }
});

test('stop/dispose during manual rebuild suppresses stale frames and watcher restart', async () => {
  for (const action of ['stop', 'dispose']) {
    const h = await previewHarness();
    const manual = h.holdManual();
    try {
      h.state.receive({ type: 'rebuild' });
      h.streams[0].exit();
      await waitFor(() => h.calls.some(a => a[0] === 'preview'));
      if (action === 'stop') h.state.receive({ type: 'stop' }); else h.LivePreviewPanel.close();
      h.state.messages = [];
      manual.resolve();
      await new Promise(resolve => setTimeout(resolve, 30));
      assert.equal(h.streams.length, 1, action);
      assert.equal(h.LivePreviewPanel.isRunning(), false, action);
      assert.equal(h.state.messages.some(m => m.type === 'frame'), false, action);
    } finally { manual.resolve(); h.LivePreviewPanel.close(); }
  }
});

test('stopping while watcher exits cancels the queued manual rebuild', async () => {
  const h = await previewHarness();
  try {
    h.state.receive({ type: 'rebuild' });
    h.state.receive({ type: 'stop' });
    h.streams[0].exit();
    await new Promise(resolve => setTimeout(resolve, 30));
    assert.equal(h.calls.some(a => a[0] === 'preview'), false);
    assert.equal(h.streams.length, 1);
    assert.equal(h.LivePreviewPanel.isRunning(), false);
  } finally { h.LivePreviewPanel.close(); }
});

test('manual rebuild failure reports the error and resumes watching', async () => {
  const h = await previewHarness();
  const manual = h.holdManual();
  try {
    h.state.receive({ type: 'rebuild' });
    h.streams[0].exit();
    await waitFor(() => h.calls.some(a => a[0] === 'preview'));
    manual.reject(new Error('Swift compilation failed'));
    await waitFor(() => h.streams.length === 2);
    assert.ok(h.state.messages.some(m => m.type === 'error' && m.text === 'Swift compilation failed'));
  } finally { manual.resolve(); h.LivePreviewPanel.close(); }
});

test('snapshot and appearance serialize clicks without restarting the watcher', async () => {
  const h = await previewHarness();
  try {
    for (const [type, text] of [['snapshot', /^Snapshot \(headless\)/], ['appearance', /^Live \(dark\)/]]) {
      h.state.messages = [];
      h.calls.length = 0;
      h.state.receive({ type, value: 'dark' });
      h.state.receive({ type: 'rebuild' });
      await waitFor(() => h.state.messages.some(m => m.type === 'frame'));
      assert.match(h.state.messages.find(m => m.type === 'frame').text, text);
      assert.equal(h.calls.some(a => a[0] === 'preview'), false);
      assert.equal(h.calls.filter(a => a[0] === 'sim' && a[1] === 'shot').length, 1);
      assert.equal(h.calls.filter(a => a[0] === 'sim' && a[1] === 'ui').length, type === 'appearance' ? 1 : 0);
      assert.equal(h.streams[0].stopped, false);
      assert.equal(h.streams.length, 1);
    }
  } finally { h.LivePreviewPanel.close(); }
});

test('spawnBinary preserves stdout bytes, redacts stderr and safely controls stdin', async t => {
  const children = [], calls = [];
  const fake = t.mock.method(childProcess, 'spawn', (binary, args, options) => {
    calls.push({ binary, args, options });
    const child = new EventEmitter();
    child.stdout = new EventEmitter();
    child.stderr = new EventEmitter();
    child.stderr.setEncoding = () => {};
    child.stdin = new EventEmitter();
    Object.assign(child.stdin, { writable: true, destroyed: false, writes: [], write(data, cb) { this.writes.push(data); cb(); }, end() { this.ended = true; } });
    child.kills = [];
    child.kill = signal => child.kills.push(signal);
    children.push(child);
    return child;
  });
  syncBuiltinESMExports();
  try {
    let output = '';
    const chunks = [], exits = [];
    const runner = new cli.BlackburnCli(() => '/binary path/blackburn', { append: s => { output += s; } });
    const handle = runner.spawnBinary(['sim', 'stream', '--token=secret'], root, c => chunks.push(c), (...args) => exits.push(args), { TEST_SECRET: 'secret' });
    const child = children[0];
    const bytes = Buffer.from([0, 255, 10, 128]);
    child.stdout.emit('data', bytes);
    assert.equal(chunks[0], bytes);
    child.stderr.emit('data', 'token=sec');
    child.stderr.emit('data', 'ret\n-----BEGIN PRIVATE KEY-----\nprivate');
    child.stderr.emit('data', '\n-----END PRIVATE KEY-----\nlast secret');
    handle.write('PING\n');
    assert.deepEqual(child.stdin.writes, ['PING\n']);
    child.stdin.destroyed = true;
    handle.write('ignored');
    child.stdin.destroyed = false;
    child.stdin.writable = false;
    handle.write('ignored');
    child.stdin.writable = true;
    child.stdin.write = () => { throw new Error('EPIPE'); };
    assert.doesNotThrow(() => handle.write('PING\n'));
    assert.doesNotThrow(() => child.stdin.emit('error', new Error('EPIPE')));
    handle.stop();
    assert.equal(child.stdin.ended, true);
    assert.deepEqual(child.kills, ['SIGINT']);
    child.emit('close', 0, null);
    child.emit('error', new Error('late secret'));
    assert.deepEqual(exits, [[0, null, undefined]]);
    assert.doesNotMatch(output, /secret|private/);
    assert.match(output, /last \[REDACTED\]/);
    assert.deepEqual(calls[0], { binary: '/binary path/blackburn', args: ['sim', 'stream', '--token=secret'], options: { cwd: root, env: { ...process.env, TEST_SECRET: 'secret' }, shell: false, stdio: ['pipe', 'pipe', 'pipe'] } });
    runner.spawnBinary([], root, () => {}, (...args) => exits.push(args));
    children[1].emit('error', new Error('token=secret'));
    children[1].emit('close', 1, null);
    assert.equal(exits.length, 2);
    assert.match(exits[1][2].message, /REDACTED/);
    runner.dispose();
    assert.deepEqual(child.kills, ['SIGINT']);
  } finally { fake.mock.restore(); syncBuiltinESMExports(); }
});

const jpeg = Buffer.from([255, 216, 0, 10, 255, 217]);
function frameBytes(data = jpeg) {
  return Buffer.concat([Buffer.from(`FRAME ${data.length} 420 840 1260 2520\n`), data]);
}

test('FrameParser handles every split, coalesced frames and invalid headers', async () => {
  const { FrameParser } = await workspaceHarness();
  const bytes = frameBytes();
  const expected = { data: jpeg, outWidth: 420, outHeight: 840, pixelWidth: 1260, pixelHeight: 2520 };
  for (let split = 0; split <= bytes.length; split++) {
    const parser = new FrameParser();
    assert.deepEqual([...parser.push(bytes.subarray(0, split)), ...parser.push(bytes.subarray(split))], [expected]);
  }
  const parser = new FrameParser();
  const frames = [];
  for (const byte of bytes) frames.push(...parser.push(Buffer.from([byte])));
  assert.deepEqual(frames, [expected]);
  assert.deepEqual(new FrameParser().push(Buffer.concat([bytes, bytes, bytes])), [expected, expected, expected]);
  for (const header of ['garbage\n', 'FRAME 0 1 1 1 1\n', 'FRAME -1 1 1 1 1\n', 'FRAME 8388609 1 1 1 1\n', 'FRAME 1 0 1 1 1\n', 'FRAME 1 1 1 1\n', 'FRAME NaN 1 1 1 1\n', 'FRAME 1 1.5 1 1 1\n', 'x'.repeat(129)]) {
    assert.throws(() => new FrameParser().push(Buffer.from(header)), /Invalid FRAME/);
  }
});

async function liveHarness() {
  const h = await workspaceHarness();
  const streams = [], binaries = [], calls = [];
  const fakeCli = {
    async run(args) {
      calls.push(args);
      if (args[0] === 'status') return JSON.stringify({ vm_state: 'running', running_mode: 'headless', stage: 'SIM_READY', leased_simulator: 'SIM', active_simulator: 'SIM' });
      if (args[0] === 'preview') assert.ok(streams.every(s => s.exited));
      return '{}';
    },
    spawnBinary(args, cwd, chunk, exit) {
      const stream = { args, cwd, chunk, exit, writes: [], stopped: false, write(s) { this.writes.push(s); }, stop() { this.stopped = true; } };
      binaries.push(stream);
      return stream;
    },
    spawnStream(args, cwd, line, exit) {
      assert.ok(streams.every(s => s.exited));
      const stream = { args, cwd, line, stopped: false, exited: false, stop() { this.stopped = true; }, exit(code = 0) { this.exited = true; exit(code, null); } };
      streams.push(stream);
      return stream;
    }
  };
  h.LivePreviewPanel.open(fakeCli, '/project');
  await waitFor(() => streams.length === 1);
  return { ...h, streams, binaries, calls };
}

test('live preview bounds frames, replays metadata, validates HID and pings on built', async () => {
  const h = await liveHarness();
  try {
    const live = h.binaries[0];
    assert.deepEqual(live.args, ['sim', 'stream', '--fps=24', '--max-width=420', '--quality=75', '--udid=SIM']);
    assert.equal(live.cwd, '/project');
    assert.deepEqual(h.streams[0].args, ['preview', '--dir=/project', '--udid=SIM', '--json', '--initial', '--poll=80ms', '--debounce=100ms']);
    h.state.messages = [];
    live.chunk(frameBytes(Buffer.from('first')));
    live.chunk(Buffer.concat([frameBytes(Buffer.from('stale')), frameBytes(Buffer.from('latest'))]));
    const sent = () => h.state.messages.filter(m => m.type === 'liveFrame');
    assert.equal(sent().length, 1);
    h.state.receive({ type: 'frameAck' });
    assert.equal(sent().length, 2);
    assert.equal(sent()[1].dataUrl, 'data:image/jpeg;base64,' + Buffer.from('latest').toString('base64'));
    h.state.receive({ type: 'frameAck' });
    live.chunk(frameBytes());
    assert.equal(sent().length, 3);
    h.streams[0].line(JSON.stringify({ Kind: 'built', Mode: 'hot-reload', DurationMs: 310, ReboundSymbols: 4, Changed: ['View.swift'] }));
    const meta = h.state.messages.find(m => m.type === 'meta');
    assert.equal(meta.text, 'Hot Reload (headless) · 310ms');
    assert.equal(meta.metaText, '⚡ Hot reloaded (4 symbols) from: View.swift');
    assert.deepEqual(live.writes, ['PING\n']);
    h.state.messages = [];
    h.state.receive({ type: 'ready' });
    assert.equal(sent()[0].dataUrl, 'data:image/jpeg;base64,' + jpeg.toString('base64'));
    assert.deepEqual(h.state.messages.find(m => m.type === 'meta'), meta);
    for (const phase of ['down', 'move', 'up']) h.state.receive({ type: 'touch', phase, nx: -1, ny: 2 });
    h.state.receive({ type: 'touch', phase: 'down', nx: 0.123456, ny: 0.987654 });
    for (const invalid of [{ phase: 'bad', nx: 0, ny: 0 }, { phase: 'down', nx: NaN, ny: 0 }, { phase: 'up', nx: 0, ny: Infinity }, { phase: 'move', nx: '0', ny: 0 }]) h.state.receive({ type: 'touch', ...invalid });
    h.state.receive({ type: 'button-home' });
    h.state.receive({ type: 'button-lock' });
    h.state.receive({ type: 'rotate-left' });
    h.state.receive({ type: 'rotate-right' });
    assert.deepEqual(live.writes.slice(1), ['TOUCH down 0.0000 1.0000\n', 'TOUCH move 0.0000 1.0000\n', 'TOUCH up 0.0000 1.0000\n', 'TOUCH down 0.1235 0.9877\n', 'BUTTON home\n', 'BUTTON lock\n', 'ROTATE left\n', 'ROTATE right\n']);
    h.workspace.isTrusted = false;
    h.state.receive({ type: 'button-home' });
    h.state.receive({ type: 'button-lock' });
    h.state.receive({ type: 'rotate-left' });
    h.state.receive({ type: 'rotate-right' });
    h.state.receive({ type: 'touch', phase: 'down', nx: 0, ny: 0 });
    assert.equal(live.writes.length, 9);
    h.state.receive({ type: 'stop' });
    assert.equal(live.stopped, true);
    assert.equal(h.streams[0].stopped, true);
    h.state.messages = [];
    live.chunk(frameBytes());
    assert.equal(sent().length, 0);
  } finally { h.LivePreviewPanel.close(); }
});

test('live rebuild waits for watcher exit while video remains active and resumes without screenshots', async () => {
  const h = await liveHarness();
  try {
    h.state.receive({ type: 'rebuild' });
    assert.equal(h.streams[0].stopped, true);
    assert.equal(h.binaries[0].stopped, false);
    assert.equal(h.calls.some(a => a[0] === 'preview'), false);
    h.streams[0].exit();
    await waitFor(() => h.streams.length === 2);
    assert.deepEqual(h.calls.find(a => a[0] === 'preview'), ['preview', '--dir=/project', '--udid=SIM', '--once', '--hot-reload=false', '--json']);
    assert.equal(h.binaries.length, 1);
    assert.deepEqual(h.binaries[0].writes, ['PING\n']);
    h.LivePreviewPanel.close();
    assert.equal(h.binaries[0].stopped, true);
    assert.equal(h.streams[1].stopped, true);
  } finally { h.LivePreviewPanel.close(); }
});

test('live stream failure or malformed frames leave the watcher running', async () => {
  for (const malformed of [false, true]) {
    const h = await liveHarness();
    try {
      if (malformed) h.binaries[0].chunk(Buffer.from('FRAME 9000000 1 1 1 1\n'));
      else h.binaries[0].exit(1, null, new Error('SSH ended'));
      assert.equal(h.LivePreviewPanel.isRunning(), true);
      assert.equal(h.streams[0].stopped, false);
      h.state.receive({ type: 'button-home' });
      assert.deepEqual(h.binaries[0].writes, []);
      if (malformed) {
        assert.equal(h.binaries[0].stopped, true);
        assert.ok(h.state.messages.some(m => m.type === 'error' && /Invalid FRAME/.test(m.text)));
      }
    } finally { h.LivePreviewPanel.close(); }
  }
});

test('live webview paints and acknowledges without changing metadata, and emits throttled pointer input', async t => {
  const { renderLivePreviewHtml } = await workspaceHarness();
  const elements = new Map(), messages = [], paints = [];
  const element = id => {
    if (!elements.has(id)) elements.set(id, {
      hidden: false, dataset: {}, handlers: {}, captured: undefined,
      classList: { add() {}, remove() {}, toggle() {} },
      addEventListener(type, fn) { this.handlers[type] = fn; },
      getBoundingClientRect: () => ({ left: 10, top: 20, width: 100, height: 200 }),
      setPointerCapture(id) { this.captured = id; },
      hasPointerCapture(id) { return this.captured === id; },
      releasePointerCapture(id) { this.captured = undefined; this.handlers.lostpointercapture?.({ pointerId: id }); }
    });
    return elements.get(id);
  };
  let receive, now = 0;
  const windowHandlers = {};
  const html = renderLivePreviewHtml(nonce, '/project');
  assert.match(html, /data-cmd="button-home" aria-label="Home"/);
  assert.match(html, /data-cmd="rotate-left" aria-label="Rotate Left"/);
  assert.match(html, /data-cmd="rotate-right" aria-label="Rotate Right"/);
  assert.match(html, /data-cmd="button-lock" aria-label="Lock"/);
  assert.match(html, /id="preview-img" draggable="false"/);
  const ids = [...html.matchAll(/\bid="([^"]+)"/g)].map(m => m[1]);
  assert.equal(new Set(ids).size, ids.length);
  const stack = [], voids = new Set(['meta', 'input', 'br', 'hr', 'link', 'img']);
  for (const tag of html.replace(/<(script|style)\b[^>]*>[\s\S]*?<\/\1>/g, '').matchAll(/<(\/?)([a-zA-Z][\w-]*)\b[^>]*>/g)) {
    if (voids.has(tag[2])) continue;
    if (tag[1]) assert.equal(stack.pop(), tag[2]); else stack.push(tag[2]);
  }
  assert.deepEqual(stack, []);
  const context = {
    acquireVsCodeApi: () => ({ postMessage: m => messages.push(m) }),
    document: { getElementById: element, querySelectorAll: () => [] },
    window: { addEventListener: (event, fn) => { windowHandlers[event] = fn; if (event === 'message') receive = fn; } },
    performance: { now: () => now }, requestAnimationFrame: fn => paints.push(fn),
    setTimeout: (fn, delay) => { assert.equal(delay, 0); paints.push(fn); }
  };
  new Script(html.match(/<script nonce="[^"]+">([\s\S]*?)<\/script>/)[1]).runInNewContext(context);
  receive({ data: { type: 'meta', text: 'Hot Reload · 310ms', metaText: '⚡ Hot reloaded', changed: [] } });
  const img = element('preview-img');
  receive({ data: { type: 'liveFrame', dataUrl: 'data:image/jpeg;base64,eA==' } });
  assert.equal(img.src, 'data:image/jpeg;base64,eA==');
  assert.equal(img.hidden, false);
  assert.equal(element('preview-placeholder').hidden, true);
  assert.equal(element('preview-status').textContent, 'Hot Reload · 310ms');
  assert.equal(element('preview-status').dataset.state, 'watching');
  assert.equal(element('preview-meta').textContent, '⚡ Hot reloaded');
  assert.equal(element('preview-error').hidden, true);
  assert.equal(messages.filter(m => m.type === 'frameAck').length, 0);
  paints.shift()();
  assert.equal(messages.at(-1).type, 'frameAck');
  context.requestAnimationFrame = undefined;
  receive({ data: { type: 'liveFrame', dataUrl: 'data:image/jpeg;base64,eQ==' } });
  paints.shift()();
  assert.equal(messages.filter(m => m.type === 'frameAck').length, 2);
  const styleVars = new Map();
  element('preview-screen').style = { setProperty(k, v) { styleVars.set(k, v); } };
  const bezelClasses = new Set();
  element('preview-bezel').classList = { toggle(cls, force) { if (force) bezelClasses.add(cls); else bezelClasses.delete(cls); } };
  receive({ data: { type: 'device', name: 'iPhone 17 Pro' } });
  assert.equal(element('device-name').textContent, 'iPhone 17 Pro');
  receive({ data: { type: 'liveFrame', dataUrl: 'data:image/jpeg;base64,eQ==', width: 874, height: 402 } });
  paints.shift()();
  assert.equal(styleVars.get('--screen-ar'), String(874 / 402));
  assert.equal(bezelClasses.has('landscape'), true);
  assert.equal(element('device-res').textContent, '874 × 402');
  const event = { button: 0, pointerId: 1, clientX: 60, clientY: 120 };
  img.handlers.pointerdown({ ...event, button: 2 });
  img.handlers.pointermove(event);
  assert.equal(messages.filter(m => m.type === 'touch').length, 0);
  img.handlers.pointerdown(event);
  assert.equal(img.captured, 1);
  img.handlers.pointermove(event);
  now = 10;
  img.handlers.pointermove(event);
  now = 31;
  img.handlers.pointermove({ ...event, clientX: 300, clientY: -20 });
  img.handlers.pointercancel(event);
  img.handlers.pointerup(event);
  assert.equal(img.captured, undefined);
  assert.deepEqual(messages.filter(m => m.type === 'touch').map(m => [m.phase, m.nx, m.ny]), [
    ['down', 0.5, 0.5], ['move', 0.5, 0.5], ['move', 1, 0], ['up', 0.5, 0.5]
  ]);

  await t.test('prevents native image drag and selection while frames update during a captured drag', () => {
    const start = messages.length;
    let prevented = 0;
    const drag = { ...event, preventDefault() { prevented++; } };
    img.handlers.pointerdown(drag);
    for (const type of ['dragstart', 'mousedown', 'selectstart']) img.handlers[type](drag);
    receive({ data: { type: 'liveFrame', dataUrl: 'data:image/jpeg;base64,eg==' } });
    assert.equal(img.src, 'data:image/jpeg;base64,eg==');
    assert.equal(img.captured, 1);
    img.handlers.pointermove(drag);
    img.handlers.pointermove(drag); // Throttled moves must still suppress browser defaults.
    img.handlers.pointermove({ ...drag, pointerId: 2 });
    img.handlers.pointerup({ ...drag, pointerId: 2 });
    assert.equal(img.captured, 1);
    img.handlers.pointerup(drag);
    assert.equal(prevented, 7);
    assert.equal(img.captured, undefined);
    assert.deepEqual(messages.slice(start).filter(m => m.type === 'touch').map(m => m.phase), ['down', 'move', 'up']);
  });

  await t.test('lost pointer capture and window blur release once at the latest coordinates', () => {
    for (const reason of ['lostpointercapture', 'blur']) {
      const start = messages.length;
      img.handlers.pointerdown(event);
      img.handlers.pointermove(event);
      img.handlers.pointermove({ ...event, clientX: 90, clientY: 180 }); // Latest move is throttled.
      img.handlers.lostpointercapture({ pointerId: 2 });
      assert.equal(img.captured, 1);
      if (reason === 'lostpointercapture') {
        img.captured = undefined;
        img.handlers.lostpointercapture({ pointerId: 1 }); // Capture events have no usable touch coordinates.
      } else windowHandlers.blur({});
      windowHandlers.blur({});
      img.handlers.lostpointercapture({ pointerId: 1 });
      img.handlers.pointerup(event);
      img.handlers.pointermove(event);
      assert.equal(img.captured, undefined);
      const touches = messages.slice(start).filter(m => m.type === 'touch');
      assert.deepEqual(touches.map(m => m.phase), ['down', 'move', 'up']);
      assert.deepEqual([touches.at(-1).nx, touches.at(-1).ny], [0.8, 0.8]);
      assert.equal(element('touch-dot').hidden, true);
    }
  });
});

test('stop during live rebuild cancels restart and rejects late live frames', async () => {
  const h = await liveHarness();
  try {
    h.state.receive({ type: 'rebuild' });
    h.state.receive({ type: 'stop' });
    h.streams[0].exit();
    h.state.messages = [];
    h.binaries[0].chunk(frameBytes());
    await new Promise(resolve => setTimeout(resolve, 30));
    assert.equal(h.binaries[0].stopped, true);
    assert.equal(h.streams.length, 1);
    assert.equal(h.calls.some(a => a[0] === 'preview'), false);
    assert.equal(h.state.messages.some(m => m.type === 'liveFrame'), false);
  } finally { h.LivePreviewPanel.close(); }
});

test('live simulator forwards frame size, strips Blackburn device suffix, and switches appearance via PING', async () => {
  const h = await workspaceHarness();
  const binaries = [], streams = [], calls = [];
  const fakeCli = {
    async run(args) {
      calls.push(args);
      if (args[0] === 'status') {
        return JSON.stringify({
          vm_state: 'running', running_mode: 'headless', stage: 'SIM_READY', leased_simulator: 'SIM-9', active_simulator: 'SIM-9',
          booted_simulators: [{ udid: 'SIM-9', name: 'iPhone 17 Pro (blackburn slim 2)' }]
        });
      }
      return '{}';
    },
    spawnBinary(args, cwd, chunk, exit) {
      const s = { args, cwd, chunk, exit, writes: [], stopped: false, write(v) { this.writes.push(v); }, stop() { this.stopped = true; } };
      binaries.push(s);
      return s;
    },
    spawnStream(args, cwd, line, exit) {
      const s = { args, cwd, line, stopped: false, stop() { this.stopped = true; }, exit() { exit(0, null); } };
      streams.push(s);
      return s;
    }
  };
  h.LivePreviewPanel.open(fakeCli, '/project');
  await waitFor(() => streams.length === 1);
  try {
    assert.deepEqual(h.state.messages.find(m => m.type === 'device'), { type: 'device', name: 'iPhone 17 Pro' });
    binaries[0].chunk(frameBytes());
    const liveMsg = h.state.messages.find(m => m.type === 'liveFrame');
    assert.equal(liveMsg.width, 420);
    assert.equal(liveMsg.height, 840);
    h.state.messages = [];
    h.state.receive({ type: 'ready' });
    assert.deepEqual(h.state.messages.find(m => m.type === 'device'), { type: 'device', name: 'iPhone 17 Pro' });
    assert.equal(h.state.messages.find(m => m.type === 'liveFrame').width, 420);
    assert.equal(h.state.messages.find(m => m.type === 'liveFrame').height, 840);
    calls.length = 0;
    h.state.receive({ type: 'appearance', value: 'dark' });
    await waitFor(() => binaries[0].writes.includes('PING\n'));
    assert.equal(calls.some(a => a[0] === 'sim' && a[1] === 'shot'), false);
    assert.ok(calls.some(a => a[0] === 'sim' && a[1] === 'ui' && a.includes('--appearance=dark')));
    assert.deepEqual(binaries[0].writes, ['PING\n']);
  } finally { h.LivePreviewPanel.close(); }
});


test('Stop VM stops LivePreviewPanel before running down', async () => {
  const { state } = await workspaceHarness();
  state.liveRunning = true;
  await state.commands.get('blackburn.stopVm')();
  assert.equal(state.liveStopped, 1);
  assert.equal(state.stoppedBeforeDown, true);
  assert.deepEqual(state.calls[0], ['down']);
});

async function readinessHarness(run) {
  const h = await workspaceHarness();
  h.workspace.isTrusted = false;
  h.LivePreviewPanel.open({ run }, '/project');
  h.workspace.isTrusted = true;
  h.state.messages = [];
  return { ...h, panel: h.LivePreviewPanel.current };
}

test('SIM_READY requires observed boot of the leased simulator', async () => {
  for (const observed of [{ active_simulator: null }, { booted_simulators: [{ udid: 'OTHER' }] }]) {
    const calls = [];
    const h = await readinessHarness(async args => {
      calls.push(args);
      return args[0] === 'status'
        ? JSON.stringify({ vm_state: 'running', running_mode: 'hybrid', stage: 'SIM_READY', leased_simulator: 'SIM-123', ...observed })
        : 'SIM-123\n';
    });
    try {
      assert.deepEqual(await h.panel.ensureSimulatorReady(), { mode: 'hybrid', udid: 'SIM-123' });
      assert.deepEqual(calls, [['status', '--json'], ['sim', 'up'], ['status', '--json']]);
    } finally { h.LivePreviewPanel.close(); }
  }
});

test('startup waits for active up operations before reusing the ready simulator', async () => {
  for (const command of ['up --mode=headless', 'sim up']) {
    const calls = [];
    let reads = 0;
    const h = await readinessHarness(async args => {
      calls.push(args);
      assert.equal(args[0], 'status', 'must not collide with the active operation');
      return JSON.stringify(++reads === 1
        ? { vm_state: 'starting', active_operation: { command } }
        : { vm_state: 'running', running_mode: 'headless', stage: 'SIM_READY', leased_simulator: 'SIM', active_simulator: 'SIM' });
    });
    try {
      const ready = h.panel.ensureSimulatorReady();
      await waitFor(() => h.state.messages.some(m => m.text === 'Waiting for Blackburn startup…'));
      assert.equal(calls.length, 1);
      assert.deepEqual(await ready, { mode: 'headless', udid: 'SIM' });
      assert.equal(calls.length, 2);
    } finally { h.LivePreviewPanel.close(); }
  }
});

test('Stop aborts and awaits in-flight simulator startup without reporting an error', async () => {
  const h = await workspaceHarness();
  const started = deferred(), finished = deferred();
  let signal, settled = false, spawned = false;
  h.LivePreviewPanel.open({
    async run(args, _cwd, _env, abortSignal) {
      if (args[0] === 'status') return '{"vm_state":"running"}';
      assert.deepEqual(args, ['sim', 'up']);
      signal = abortSignal;
      started.resolve();
      try {
        await new Promise((_, reject) => signal.addEventListener('abort', () => {
          finished.promise.then(() => reject(new Error('Operation cancelled')));
        }, { once: true }));
      } finally { settled = true; }
    },
    spawnStream() { spawned = true; return { stop() {} }; }
  }, '/project');
  try {
    await started.promise;
    let stopped = false;
    const stop = h.LivePreviewPanel.stop().then(() => { stopped = true; });
    assert.equal(signal.aborted, true);
    await Promise.resolve();
    assert.equal(stopped, false);
    assert.equal(settled, false);
    finished.resolve();
    await stop;
    assert.equal(settled, true);
    assert.equal(spawned, false);
    assert.equal(h.LivePreviewPanel.isRunning(), false);
    assert.equal(h.state.messages.some(m => m.type === 'error'), false);
  } finally { finished.resolve(); h.LivePreviewPanel.close(); }
});

test('stream non-zero exit reports an error and built events fetch fallback screenshots', async () => {
  const h = await liveHarness();
  try {
    const panel = h.LivePreviewPanel.current;
    h.binaries[0].exit(7, null);
    assert.ok(h.state.messages.some(m => m.type === 'error' && m.text === 'Live simulator stream exited with code 7'));
    assert.equal(h.LivePreviewPanel.isRunning(), true);
    assert.equal(h.streams[0].stopped, false);
    assert.equal(panel.liveStream, undefined);
    assert.equal(panel.pendingLiveFrame, undefined);
    assert.equal(panel.liveFrameInFlight, false);
    writeFileSync(panel.shotPath, 'fallback-png');
    h.streams[0].line('{"Kind":"built"}');
    await waitFor(() => h.state.messages.some(m => m.type === 'frame'));
    assert.ok(h.calls.some(a => a[0] === 'sim' && a[1] === 'shot'));
    assert.equal(h.state.messages.find(m => m.type === 'frame').dataUrl, 'data:image/png;base64,' + Buffer.from('fallback-png').toString('base64'));
  } finally { h.LivePreviewPanel.close(); }
});

test('device names match only the active or leased UDID', async () => {
  const h = await readinessHarness(async () => '{}');
  try {
    const booted_simulators = [{ udid: 'OTHER', name: 'Wrong iPhone' }, { udid: 'LEASED', name: 'Leased iPhone' }, { udid: 'ACTIVE', name: 'Active iPhone (blackburn slim)' }, { udid: 'LEGACY', name: 'Legacy iPhone (macbox slim)' }];
    assert.equal(h.panel.extractDeviceName({ leased_simulator: 'MISSING', booted_simulators }), undefined);
    assert.equal(h.panel.extractDeviceName({ active_simulator: 'MISSING', leased_simulator: 'LEASED', booted_simulators }), undefined);
    assert.equal(h.panel.extractDeviceName({ booted_simulators }), undefined);
    assert.equal(h.panel.extractDeviceName({ active_simulator: '  ', leased_simulator: 'LEASED', booted_simulators }), 'Leased iPhone');
    assert.equal(h.panel.extractDeviceName({ active_simulator: 'ACTIVE', leased_simulator: 'LEASED', booted_simulators }), 'Active iPhone');
    assert.equal(h.panel.extractDeviceName({ active_simulator: 'LEGACY', leased_simulator: 'LEASED', booted_simulators }), 'Legacy iPhone');
  } finally { h.LivePreviewPanel.close(); }
});

test('Wayland launch restarts headless presentation through view set native', async () => {
  for (const info of [{ vm_state: 'running', running_mode: 'headless' }, { vm_state: 'running', viewer_type: 'none' }, { vm_state: 'stopped' }]) {
    const { state } = await workspaceHarness();
    state.info = info;
    await state.commands.get('blackburn.launchWaylandSimulator')();
    assert.deepEqual(state.calls, info.vm_state === 'running'
      ? [['status', '--json'], ['view', 'set', 'native', '--allow-restart']]
      : [['status', '--json'], ['up', '--mode=local', '--wait=simulator'], ['view', 'set', 'native']]);
  }
});

test('sidebar refresh ignores stale loads without clearing the current pending load', async () => {
  const { ProjectTreeProvider } = await workspaceHarness();
  const requests = [];
  const tree = new ProjectTreeProvider({ run() { const request = deferred(); requests.push(request); return request.promise; } }, () => '/project');
  const old = tree.getChildren();
  tree.refresh();
  const current = tree.getChildren();
  requests[0].resolve('{"Name":"Old","BundleID":"old"}');
  await old;
  assert.equal(tree.getChildren(), current);
  assert.equal(requests.length, 2);
  requests[1].resolve('{"Name":"New","BundleID":"new"}');
  assert.equal((await current)[0].label, 'New');
  assert.equal((await tree.getChildren())[0].label, 'New');
  assert.equal(requests.length, 2);
  tree.refresh();
  const stale = tree.getChildren();
  tree.refresh();
  const fresh = tree.getChildren();
  requests[3].resolve('{"Name":"Newest","BundleID":"newest"}');
  await fresh;
  requests[2].resolve('{"Name":"Stale","BundleID":"stale"}');
  await stale;
  assert.equal((await tree.getChildren())[0].label, 'Newest');
});

test('CLI run kills its child on abort and removes its listener on completion', async t => {
  const children = [];
  const fake = t.mock.method(childProcess, 'execFile', (_binary, _args, _options, callback) => {
    const child = { stdout: new EventEmitter(), stderr: new EventEmitter(), stdin: { end() {} }, kills: [], kill(signal) { this.kills.push(signal); }, callback };
    children.push(child);
    return child;
  });
  syncBuiltinESMExports();
  const runner = new cli.BlackburnCli(() => 'blackburn', { append() {} });
  try {
    const already = new AbortController();
    already.abort();
    await assert.rejects(runner.run([], root, {}, already.signal), /^Error: Operation cancelled$/);
    assert.equal(children.length, 0);
    const controller = new AbortController();
    const running = runner.run(['sim', 'up'], root, {}, controller.signal);
    controller.abort();
    await assert.rejects(running, /^Error: Operation cancelled$/);
    assert.deepEqual(children[0].kills, ['SIGTERM']);
    children[0].callback(new Error('terminated'), '');
    const complete = new AbortController();
    const done = runner.run(['status'], root, {}, complete.signal);
    children[1].callback(null, '{}');
    assert.equal(await done, '{}');
    complete.abort();
    assert.deepEqual(children[1].kills, []);
    runner.dispose();
    assert.deepEqual(children[0].kills, ['SIGTERM']);
  } finally { fake.mock.restore(); syncBuiltinESMExports(); }
});

test('remote readiness preserves mode and paused VMs fail clearly', async () => {
  for (const vm_state of ['reachable', 'paused']) {
    const calls = [];
    const h = await readinessHarness(async args => { calls.push(args); return JSON.stringify({ vm_state, running_mode: 'hybrid', stage: 'SIM_READY', leased_simulator: 'SIM', booted_simulators: [{ udid: 'SIM', name: 'Remote iPhone' }] }); });
    try {
      if (vm_state === 'paused') await assert.rejects(h.panel.ensureSimulatorReady(), /macOS VM is paused; resume it first\./);
      else assert.deepEqual(await h.panel.ensureSimulatorReady(), { mode: 'hybrid', udid: 'SIM' });
      assert.deepEqual(calls, [['status', '--json']]);
    } finally { h.LivePreviewPanel.close(); }
  }
});

test('preview waits for lifecycle commands and Stop can cancel that wait', async () => {
  const h = await workspaceHarness();
  const lifecycle = deferred();
  let reads = 0, spawned = false;
  h.LivePreviewPanel.open({
    async run() { reads++; return '{}'; },
    spawnStream() { spawned = true; return { stop() {} }; }
  }, '/project', 'local', () => {}, () => lifecycle.promise);
  try {
    await new Promise(resolve => setTimeout(resolve, 10));
    assert.equal(reads, 0);
    await h.LivePreviewPanel.stop();
    assert.equal(spawned, false);
    assert.equal(h.LivePreviewPanel.isRunning(), false);
    assert.equal(h.state.messages.some(m => m.type === 'error'), false);
  } finally { lifecycle.resolve(); h.LivePreviewPanel.close(); }
});

test('extension passes a lifecycle barrier to preview and clears it after exclusive work', async () => {
  const { state } = await workspaceHarness();
  const startup = deferred();
  state.run = () => startup.promise;
  const command = state.commands.get('blackburn.startHeadless')();
  await waitFor(() => state.calls.length === 1);
  await state.commands.get('blackburn.startLivePreview')();
  let released = false;
  const waiting = state.waitForLifecycle().then(() => { released = true; });
  await Promise.resolve();
  assert.equal(released, false);
  startup.resolve('{}');
  await command;
  await waiting;
  assert.equal(released, true);
  await state.waitForLifecycle();
});
