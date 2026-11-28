import * as vscode from 'vscode';
import type { BlackburnCli, Section } from './blackburnCli';
import { parseJsonOutput } from './blackburnCli';

type Row = { label: string; detail?: string; icon: string; section?: Section; command?: string };
const record = (v: unknown): Record<string, unknown> => v && typeof v === 'object' && !Array.isArray(v) ? v as Record<string, unknown> : {};
const list = (v: unknown): unknown[] => Array.isArray(v) ? v : [];
const toolVersion = (v: unknown): string => String(v).replace(/\x1b\[[0-9;]*m/g, '').split(/\r?\n/).map(line => line.trim()).find(Boolean)?.slice(0, 120) || 'Available';
abstract class WorkspaceTree implements vscode.TreeDataProvider<vscode.TreeItem>, vscode.Disposable {
  private changed = new vscode.EventEmitter<vscode.TreeItem | undefined>();
  readonly onDidChangeTreeData = this.changed.event;
  private rows: Row[] = [];
  private generation = 0;
  private loading?: Promise<vscode.TreeItem[]>;
  protected cli: BlackburnCli;
  protected dir: () => string;
  protected previewActive: () => boolean;
  constructor(cli: BlackburnCli, dir: () => string, previewActive: () => boolean = () => false) { this.cli = cli; this.dir = dir; this.previewActive = previewActive; }
  protected previewRow(): Row {
    return this.previewActive()
      ? { label: 'Live UI Preview (Running)', detail: 'Click to stop', icon: 'debug-stop', command: 'blackburn.stopLivePreview' }
      : { label: 'Live UI Preview (Canvas)', detail: 'Auto-rebuild on save', icon: 'open-preview', command: 'blackburn.startLivePreview' };
  }
  protected abstract load(): Promise<Row[]>;
  refresh(): void { this.generation++; this.rows = []; this.loading = undefined; this.changed.fire(undefined); }
  getTreeItem(item: vscode.TreeItem): vscode.TreeItem { return item; }
  getChildren(): Promise<vscode.TreeItem[]> {
    if (!this.loading) {
      const gen = this.generation;
      const currentLoadingPromise = this.children(gen).finally(() => {
        if (this.loading === currentLoadingPromise) this.loading = undefined;
      });
      this.loading = currentLoadingPromise;
    }
    return this.loading;
  }
  private async children(gen: number): Promise<vscode.TreeItem[]> {
    if (!this.dir() || !vscode.workspace.isTrusted) return [new vscode.TreeItem('Open and trust your iOS project folder')];
    if (!this.rows.length) {
      let loaded: Row[];
      try { loaded = await this.load(); }
      catch (error) { loaded = [{ label: 'Status unavailable', detail: String(error), icon: 'warning', section: 'diagnostics' }]; }
      if (gen === this.generation) this.rows = loaded;
    }
    return this.rows.map(row => {
      const item = new vscode.TreeItem(row.label); item.description = row.detail;
      item.tooltip = [row.label, row.detail].filter(Boolean).join('\n');
      item.iconPath = new vscode.ThemeIcon(row.icon); item.contextValue = row.command ? 'blackburn.command' : 'blackburn.section';
      item.command = row.command ? { command: row.command, title: row.label } : { command: 'blackburn.openSection', title: row.label, arguments: [row.section ?? 'general'] };
      return item;
    });
  }
  protected async json(args: string[]): Promise<Record<string, unknown>> { return record(parseJsonOutput(await this.cli.run(args, this.dir()))); }
  dispose(): void { this.changed.dispose(); }
}
export class ProjectTreeProvider extends WorkspaceTree {
  protected async load(): Promise<Row[]> {
    let p: Record<string, unknown> = {}, diagnostic = '';
    try { p = await this.json(['project', 'info', '--dir=' + this.dir(), '--json']); } catch (error) { diagnostic = String(error); }
    if (!diagnostic && ![p.ProjectYML, p.Xcodeproj, p.Workspace, p.SwiftPM, p.BundleID].some(Boolean)) {
      return [{ label: 'New iOS Project (Empty Folder)', icon: 'new-file', section: 'general' }];
    }
    return [
      { label: String(p.DisplayName || p.Name || 'Select or create an iOS project'), detail: diagnostic || String(p.Framework || ''), icon: 'project', section: 'general' },
      ...(p.SwiftPM ? [{ label: 'Swift Playgrounds App (.swiftpm)', detail: String(p.SwiftPM), icon: 'package', section: 'general' as Section }] : []),
      { label: 'Framework', detail: String(p.Framework || 'See Toolchain for Flutter / RN / KMP info'), icon: 'code', section: 'general' },
      { label: 'Bundle ID', detail: String(p.BundleID || 'Not configured'), icon: 'symbol-namespace', section: 'general' },
      { label: 'Scheme & build settings', detail: String(p.Name || 'Choose in workspace'), icon: 'settings-gear', section: 'general' },
      { label: 'Targets & Resources', icon: 'layers', section: 'targets' },
      ...list(p.Capabilities).map(c => ({ label: String(record(c).Name || record(c).ID), icon: 'shield', section: 'signing' as Section })),
      { label: 'Signing & Capabilities', icon: 'shield', section: 'signing' },
      ...list(p.Packages).map(c => ({ label: String(record(c).Name), detail: String(record(c).Requirement || ''), icon: 'package', section: 'packages' as Section })),
      { label: 'Swift Packages', icon: 'package', section: 'packages' },
      { label: 'Compliance & Privacy', icon: 'checklist', section: 'compliance' },
      this.previewRow(),
      { label: 'Open Xcode Workspace', icon: 'window', command: 'blackburn.openWorkspace' }
    ];
  }
}
export class SimulatorTreeProvider extends WorkspaceTree {
  protected async load(): Promise<Row[]> {
    let s: Record<string, unknown> = {}, diagnostic = '';
    try { s = await this.json(['status', '--json']); } catch (error) { diagnostic = String(error); }
    return [
      { label: 'macOS VM', detail: diagnostic || String(s.vm_state || 'Unknown'), icon: 'server-environment', section: 'device' },
      { label: 'Leased simulator', detail: String(s.leased_simulator || 'None'), icon: 'device-mobile', section: 'device' },
      { label: 'Presentation', detail: String(s.viewer_type || 'Unknown'), icon: 'desktop-download', section: 'device' },
      { label: 'Launch Native Wayland Simulator', icon: 'play', command: 'blackburn.launchWaylandSimulator' },
      this.previewRow(),
      { label: 'Open Simulator.app', icon: 'device-mobile', command: 'blackburn.openSimulator' },
      { label: 'Appearance · Dynamic Type · 9:41 · Screenshots', icon: 'settings-gear', section: 'device' },
      { label: 'Start headless', icon: 'server', command: 'blackburn.startHeadless' },
      { label: 'Stop VM', icon: 'debug-stop', command: 'blackburn.stopVm' }
    ];
  }
}
export class SigningTreeProvider extends WorkspaceTree {
  protected async load(): Promise<Row[]> {
    let s: Record<string, unknown> = {}, auth: Record<string, unknown> = {};
    const results = await Promise.allSettled([this.json(['signing', 'status', '--json']), this.json(['deploy', 'auth', 'status', '--json'])]);
    if (results[0].status === 'fulfilled') s = results[0].value;
    if (results[1].status === 'fulfilled') auth = results[1].value;
    return [
      { label: 'Signing keychain', detail: String(s.keychain || 'Status unavailable'), icon: 'key', section: 'signing' },
      ...list(s.identities).map(v => ({ label: String(v), icon: 'verified', section: 'signing' as Section })),
      { label: 'App Store Connect', detail: results[1].status === 'rejected' ? 'Status unavailable' : auth.configured ? 'Configured' : 'Needs credentials', icon: 'shield', section: 'signing' },
      ...['Archive IPA', 'Validate & Upload', 'App Store Metadata', 'TestFlight Groups', 'App Review Submit'].map(label => ({ label, icon: 'rocket', section: 'organizer' as Section }))
    ];
  }
}
export class ToolchainTreeProvider extends WorkspaceTree {
  protected async load(): Promise<Row[]> {
    let t: Record<string, unknown> = {}, diagnostic = '';
    try { t = await this.json(['toolchain', 'status', '--json']); } catch (error) { diagnostic = String(error); }
    return [
      { label: 'Xcode / toolchain', detail: diagnostic || String(t.selected_xcode || 'Not selected'), icon: 'tools', section: 'toolchain' },
      ...['host', 'guest'].flatMap(side => list(t[side]).map(v => { const tool = record(v); return { label: side + ' / ' + String(tool.name), detail: tool.ok ? toolVersion(tool.version || 'Available') : toolVersion(tool.detail || 'Missing'), icon: tool.ok ? 'pass' : 'warning', section: 'toolchain' as Section }; })),
      ...list(t.sdks).map(v => ({ label: String(record(v).display_name), detail: String(record(v).version), icon: 'library', section: 'toolchain' as Section })),
      { label: 'Sync Apple Tools', icon: 'sync', section: 'toolchain' },
      { label: 'Crash Reports & Diagnostics', icon: 'bug', section: 'diagnostics' },
      { label: 'XCTest / XCUITest', icon: 'beaker', command: 'blackburn.runTests' }
    ];
  }
}
