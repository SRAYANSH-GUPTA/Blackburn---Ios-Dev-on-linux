import * as vscode from 'vscode';
import { randomBytes } from 'node:crypto';
import { actions, buildActionArgs, parseJsonOutput, redactSecrets } from './blackburnCli';
import type { BlackburnCli, Values } from './blackburnCli';
import { renderXcodeWebviewHtml, sections } from './webviewHtml';
const commands = new Set(['buildAndRun', 'runTests', 'launchWaylandSimulator', 'openSimulator', 'startHeadless', 'stopVm', 'generateIdeConfig', 'startLivePreview']);
export class XcodePanel implements vscode.Disposable {
  private static current?: XcodePanel;
  private subscriptions: vscode.Disposable[] = [];
  private busy = false;
  private section: string;
  private panel: vscode.WebviewPanel;
  private cli: BlackburnCli;
  private dir: string;
  private refresh: () => void;
  private constructor(panel: vscode.WebviewPanel, cli: BlackburnCli, dir: string, initial: string, refresh: () => void) {
    this.panel = panel; this.cli = cli; this.dir = dir; this.refresh = refresh;
    this.section = initial;
    panel.webview.html = renderXcodeWebviewHtml(randomBytes(24).toString('hex'), initial, dir);
    this.subscriptions.push(panel.webview.onDidReceiveMessage((message: unknown) => { void this.receive(message); }));
    this.subscriptions.push(panel.onDidDispose(() => { if (XcodePanel.current === this) XcodePanel.current = undefined; this.subscriptions.forEach(s => s.dispose()); }));
  }
  static open(cli: BlackburnCli, dir: string, section = 'general', refresh: () => void = () => {}): void {
    if (!Object.hasOwn(sections, section)) section = 'general';
    if (this.current && this.current.dir !== dir) this.current.dispose();
    if (this.current) { this.current.section = section; this.current.panel.reveal(); void this.current.panel.webview.postMessage({ type: 'section', section }); void this.current.syncProject(); return; }
    const panel = vscode.window.createWebviewPanel('blackburn.xcodeWorkspace', 'Blackburn: Xcode Workspace', vscode.ViewColumn.One, { enableScripts: true, localResourceRoots: [], retainContextWhenHidden: true });
    this.current = new XcodePanel(panel, cli, dir, section, refresh);
  }
  static sync(dir?: string): void {
    if (!this.current) return;
    if (dir && this.current.dir !== dir) { this.open(this.current.cli, dir, this.current.section, this.current.refresh); return; }
    void this.current.syncProject();
  }
  static progress(text: string): void { void this.current?.panel.webview.postMessage({ type: 'progress', text: redactSecrets(text) }); }
  static notice(text: string, error = false): void { void this.current?.panel.webview.postMessage({ type: 'notice', text: redactSecrets(text), error }); }
  static close(): void { this.current?.dispose(); }
  private async syncProject(): Promise<void> {
    if (!vscode.workspace.isTrusted || !this.dir) return;
    try {
      const out = await this.cli.run(['project', 'info', '--dir=' + this.dir, '--json'], this.dir);
      const info = parseJsonOutput(out) as Record<string, unknown>;
      await this.panel.webview.postMessage({ type: 'projectInfo', info, dir: this.dir });
    } catch {
      await this.panel.webview.postMessage({ type: 'projectInfo', info: {}, dir: this.dir });
    }
  }
  private async receive(message: unknown): Promise<void> {
    if (!message || typeof message !== 'object' || Array.isArray(message)) return;
    const m = message as Record<string, unknown>;
    if (m.type === 'ready') { await this.panel.webview.postMessage({ type: 'section', section: this.section }); void this.syncProject(); return; }
    if (m.type === 'command' && typeof m.command === 'string' && commands.has(m.command)) { await vscode.commands.executeCommand('blackburn.' + m.command); return; }
    if (m.type !== 'action' || typeof m.action !== 'string' || !Object.hasOwn(actions, m.action) || typeof m.requestId !== 'string' || !/^\d{1,12}$/.test(m.requestId)) return;
    const reply = async (text: string, error = false) => { await this.panel.webview.postMessage({ type: 'result', requestId: m.requestId, text: redactSecrets(text), error }); };
    if (!vscode.workspace.isTrusted) { await reply('Trust this workspace before running Blackburn.', true); return; }
    if (this.busy) { await reply('Another workspace action is running. Try again after it completes.', true); return; }
    this.busy = true;
    try {
      if (!m.values || typeof m.values !== 'object' || Array.isArray(m.values)) throw new Error('Invalid form values');
      const values = m.values as Values;
      const args = buildActionArgs(m.action, values, this.dir);
      if (m.action === 'submit') {
        const choice = await vscode.window.showWarningMessage(`Submit App Store version ${String(values['version-id'])} to Apple for review?`, { modal: true }, 'Submit for App Review');
        if (choice !== 'Submit for App Review') { await reply('Submission cancelled.'); return; }
      }
      const env: NodeJS.ProcessEnv = {};
      if (m.action === 'keychainInit' || m.action === 'p12Import') {
        const password = await vscode.window.showInputBox({ prompt: 'Signing keychain password', password: true, ignoreFocusOut: true });
        if (!password) { await reply('Cancelled: keychain password is required.'); return; }
        env.BLACKBURN_KEYCHAIN_PASSWORD = password;
      }
      if (m.action === 'p12Import') {
        const password = await vscode.window.showInputBox({ prompt: 'P12 certificate password', password: true, ignoreFocusOut: true });
        if (!password) { await reply('Cancelled: P12 password is required.'); return; }
        env.BLACKBURN_P12_PASSWORD = password;
      }
      const result = await this.cli.run(args, this.dir, env);
      let formatted = result;
      if (actions[m.action].json) { try { formatted = JSON.stringify(JSON.parse(result), null, 2); } catch { /* CLI errors and non-JSON diagnostics remain readable. */ } }
      await reply(formatted || 'Completed.'); this.refresh();
      if (m.action === 'projectInit' || m.action === 'projectSet' || m.action === 'projectGenerate' || m.action === 'targetAdd') void this.syncProject();
    } catch (error) { await reply(error instanceof Error ? error.message : String(error), true); }
    finally { this.busy = false; }
  }
  dispose(): void { this.panel.dispose(); }
}
