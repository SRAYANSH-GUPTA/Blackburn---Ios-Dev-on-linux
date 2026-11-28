import * as vscode from 'vscode';
import { BlackburnCli, buildActionArgs, parseJsonOutput } from './blackburnCli';
import { LivePreviewPanel } from './livePreviewPanel';
import { ProjectTreeProvider, SimulatorTreeProvider, SigningTreeProvider, ToolchainTreeProvider } from './sidebarProviders';
import { XcodePanel } from './xcodePanel';
import { sections } from './webviewHtml';

export function activate(context: vscode.ExtensionContext): void {
  const output = vscode.window.createOutputChannel('Blackburn iOS');
  const cli = new BlackburnCli(() => vscode.workspace.getConfiguration('blackburn').get<string>('binaryPath', 'blackburn'), output, text => XcodePanel.progress(text));
  let projectDir = vscode.workspace.workspaceFolders?.[0]?.uri.fsPath ?? '';
  const dir = () => projectDir;
  const previewActive = () => LivePreviewPanel.isRunning();
  const providers = [new ProjectTreeProvider(cli, dir, previewActive), new SimulatorTreeProvider(cli, dir, previewActive), new SigningTreeProvider(cli, dir), new ToolchainTreeProvider(cli, dir)];
  const refresh = () => { providers.forEach(p => p.refresh()); XcodePanel.sync(projectDir); };
  for (const [index, id] of ['projectView', 'simulatorView', 'signingView', 'toolchainView'].entries()) context.subscriptions.push(vscode.window.registerTreeDataProvider('blackburn.' + id, providers[index]));
  async function workspace(): Promise<string> {
    if (!vscode.workspace.isTrusted) throw new Error('Trust this workspace before running Blackburn.');
    const folders = vscode.workspace.workspaceFolders;
    if (!folders?.length) throw new Error('Open the iOS project folder in VS Code first.');
    if (folders.length > 1) {
      const picked = await vscode.window.showWorkspaceFolderPick({ placeHolder: 'Choose your iOS project' });
      if (!picked) throw new Error('Project selection cancelled.');
      if (picked.uri.fsPath !== projectDir) { projectDir = picked.uri.fsPath; refresh(); }
    } else projectDir = folders[0].uri.fsPath;
    return projectDir;
  }
  let operation = false;
  let activeLifecycle: Promise<void> | undefined;
  const register = (id: string, fn: (...args: unknown[]) => Promise<void> | void, exclusive = false) => {
    context.subscriptions.push(vscode.commands.registerCommand('blackburn.' + id, async (...args: unknown[]) => {
      if (exclusive && operation) { void vscode.window.showInformationMessage('A Blackburn operation is already running.'); return; }
      if (exclusive) operation = true;
      let lifecycleDone: (() => void) | undefined;
      if (exclusive) activeLifecycle = new Promise(resolve => { lifecycleDone = resolve; });
      try { await fn(...args); }
      catch (error) { const message = error instanceof Error ? error.message : String(error); XcodePanel.notice(message, true); void vscode.window.showErrorMessage(message); }
      finally { if (exclusive) { activeLifecycle = undefined; lifecycleDone?.(); operation = false; } }
    }));
  };
  const run = async (args: string[], cwd: string) => { output.show(true); try { await cli.run(args, cwd); XcodePanel.notice('Completed: ' + args.slice(0, 2).join(' ')); } finally { refresh(); } };
  register('openWorkspace', async () => { XcodePanel.open(cli, await workspace(), 'general', refresh); });
  register('openSection', async section => {
    let target = section instanceof vscode.TreeItem ? section.command?.arguments?.[0] : section;
    if (typeof target !== 'string') {
      const picked = await vscode.window.showQuickPick(Object.entries(sections).map(([id, label]) => ({ label, id })), { placeHolder: 'Open Xcode Workspace section' });
      if (!picked) return;
      target = picked.id;
    }
    XcodePanel.open(cli, await workspace(), String(target), refresh);
  });
  register('refresh', refresh);
  const launchWayland = async () => {
    const cwd = await workspace();
    let status: Record<string, unknown> = {};
    try { status = parseJsonOutput(await cli.run(['status', '--json'], cwd)) as Record<string, unknown>; } catch {}
    if (status?.vm_state === 'running' && (status.running_mode === 'headless' || status.viewer_type === 'none')) {
      await run(['view', 'set', 'native', '--allow-restart'], cwd);
      return;
    }
    await run(['up', '--mode=local', '--wait=simulator'], cwd);
    await run(['view', 'set', 'native'], cwd);
  };
  register('startLivePreview', async () => {
    const cwd = await workspace();
    const mode = vscode.workspace.getConfiguration('blackburn').get<string>('defaultMode', 'local');
    LivePreviewPanel.open(cli, cwd, mode, refresh, () => activeLifecycle ?? Promise.resolve());
  });
  register('stopLivePreview', () => { LivePreviewPanel.stop(); refresh(); });
  register('launchWaylandSimulator', launchWayland, true);
  register('openSimulator', launchWayland, true);
  register('startHeadless', async () => { await run(['up', '--mode=headless', '--wait=simulator'], await workspace()); }, true);
  register('stopVm', async () => { await LivePreviewPanel.stop(); await run(['down'], await workspace()); }, true);
  register('buildAndRun', async () => {
    const cwd = await workspace();
    const mode = vscode.workspace.getConfiguration('blackburn').get<string>('defaultMode', 'local');
    await run(['up', '--mode=' + (mode === 'headless' ? 'headless' : 'local'), '--wait=simulator'], cwd);
    await run(['build', '--target=simulator', '--dir=' + cwd], cwd);
    XcodePanel.notice('Simulator build completed. ' + (mode === 'headless' ? 'Headless simulator is ready.' : 'Native Wayland simulator is ready.'));
  }, true);
  register('runTests', async () => { await run(['test', '--dir=' + await workspace()], projectDir); }, true);
  register('generateIdeConfig', async () => {
    const cwd = await workspace();
    const mode = vscode.workspace.getConfiguration('blackburn').get<string>('defaultMode', 'local');
    await run(['ide', 'config', '--dir=' + cwd, '--mode=' + (mode === 'headless' ? 'headless' : 'local')], cwd);
    // Native SourceKit requires a separate CLI operation; ide config only writes launch/tasks.
    const files = await vscode.workspace.findFiles(new vscode.RelativePattern(cwd, '**/project.yml'), '**/node_modules/**', 1);
    const native = files.length || (await vscode.workspace.findFiles(new vscode.RelativePattern(cwd, '**/*.xcodeproj/project.pbxproj'), '**/node_modules/**', 1)).length
      || (await vscode.workspace.findFiles(new vscode.RelativePattern(cwd, '**/*.swiftpm/Package.swift'), '**/node_modules/**', 1)).length;
    const flutter = (await vscode.workspace.findFiles(new vscode.RelativePattern(cwd, 'pubspec.yaml'), undefined, 1)).length;
    const rn = (await vscode.workspace.findFiles(new vscode.RelativePattern(cwd, 'package.json'), undefined, 1)).length;
    if (native && !flutter && !rn) await run(buildActionArgs('lsp', {}, cwd), cwd);
  }, true);
  const status = vscode.window.createStatusBarItem(vscode.StatusBarAlignment.Left, 25);
  status.text = '$(device-mobile) Blackburn: Wayland iOS'; status.tooltip = 'Open Blackburn Xcode Workspace'; status.command = 'blackburn.openWorkspace'; status.show();
  context.subscriptions.push(output, cli, status, ...providers, { dispose: () => { XcodePanel.close(); LivePreviewPanel.close(); } },
    vscode.workspace.onDidChangeWorkspaceFolders(() => { projectDir = vscode.workspace.workspaceFolders?.[0]?.uri.fsPath ?? ''; refresh(); if (projectDir) XcodePanel.sync(projectDir); }),
    vscode.workspace.onDidChangeConfiguration(event => { if (event.affectsConfiguration('blackburn')) refresh(); }));
}
export function deactivate(): void { XcodePanel.close(); LivePreviewPanel.close(); }
