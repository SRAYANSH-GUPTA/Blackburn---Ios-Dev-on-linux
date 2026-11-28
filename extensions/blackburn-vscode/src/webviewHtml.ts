import { actions } from './blackburnCli';
import type { Field, Section } from './blackburnCli';
export const sections: Record<Section, string> = {
  general: 'General & Build Settings', signing: 'Signing & Capabilities', targets: 'Targets & Resources', packages: 'Swift Packages', compliance: 'Compliance & Privacy', device: 'Simulator & Wayland', diagnostics: 'Diagnostics', organizer: 'Organizer & App Store Connect', toolchain: 'Toolchain & Ecosystem'
};
export const escapeHtml = (s: string): string => s.replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]!);
function renderField(f: Field, id: string, actionId: string, projectDir: string): string {
  const value = actionId === 'projectInit' && f.name === 'dir' && !f.value ? projectDir : (f.value ?? '');
  const attrs = `id="${id}" name="${escapeHtml(f.name)}"${f.required || f.name === '@confirm' ? ' required' : ''}${f.placeholder ? ` placeholder="${escapeHtml(f.placeholder)}"` : ''}`;
  const label = `<label for="${id}">${escapeHtml(f.label)}</label>`;
  if (f.type === 'checkbox') return `<div class="check"><input type="checkbox" ${attrs}>${label}</div>`;
  const control = f.options ? `<select ${attrs}>${f.required ? '' : '<option value="">Default</option>'}${f.options.map(o => `<option value="${escapeHtml(o)}"${value === o ? ' selected' : ''}>${escapeHtml(o)}</option>`).join('')}</select>`
    : f.type === 'textarea' ? `<textarea ${attrs} rows="3">${escapeHtml(value)}</textarea>` : `<input ${attrs} type="text" value="${escapeHtml(value)}" autocomplete="off" spellcheck="false">`;
  return `<div class="field">${label}${control}</div>`;
}
export function renderXcodeWebviewHtml(nonce: string, initialSection: string, projectDir: string): string {
  if (!/^[a-zA-Z0-9]+$/.test(nonce)) throw new Error('Invalid CSP nonce');
  const initial = Object.hasOwn(sections, initialSection) ? initialSection : 'general';
  const navigation = Object.entries(sections).map(([id, title]) => `<button type="button" data-section="${id}" aria-controls="section-${id}" aria-pressed="${id === initial}">${escapeHtml(title)}</button>`).join('');
  const pages = Object.entries(sections).map(([section, title]) => `<section id="section-${section}"${section === initial ? '' : ' hidden'}><header class="page-title"><h1>${escapeHtml(title)}</h1><p>${section === 'device' ? 'Use the native Wayland window to interact with the real iOS Simulator.' : section === 'compliance' ? 'Review Required Reason APIs, missing Info.plist usage descriptions, encryption findings and AppIcon alpha warnings before submission.' : 'Manage your iOS workspace from VS Code.'}</p></header>${section === 'device' ? '<div class="device-toolbar"><button data-command="launchWaylandSimulator">Launch Native Wayland Simulator</button><button data-command="openSimulator">Open Simulator.app</button><button data-command="startHeadless">Start headless</button><button data-command="stopVm">Stop VM</button></div>' : ''}${Object.entries(actions).filter(([, a]) => a.section === section).map(([id, a]) => `<form data-action="${id}"><h2>${escapeHtml(a.title)}</h2><div class="fields">${a.fields.map((f, i) => renderField(f, id + '-field-' + i, id, projectDir)).join('')}</div><div class="form-footer"><button type="submit">${a.fields.length ? a.title : 'Run ' + a.title}</button><span class="form-status" role="status" aria-live="polite"></span></div><pre class="result" aria-label="${escapeHtml(a.title)} result" hidden></pre></form>`).join('')}</section>`).join('');
  return `<!DOCTYPE html><html lang="en"><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width, initial-scale=1.0"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; script-src 'nonce-${nonce}'"><title>Blackburn: Xcode Workspace</title><style>
*{box-sizing:border-box}body{margin:0;color:var(--vscode-editor-foreground);background:var(--vscode-editor-background);font:13px/1.5 -apple-system,BlinkMacSystemFont,"SF Pro Text",system-ui,sans-serif}button,input,select,textarea{font:inherit}button{cursor:pointer;border:1px solid var(--vscode-button-border,var(--vscode-panel-border));border-radius:5px;padding:5px 11px;background:var(--vscode-button-secondaryBackground);color:var(--vscode-button-secondaryForeground)}button:hover{background:var(--vscode-button-secondaryHoverBackground)}button:focus-visible,input:focus-visible,select:focus-visible,textarea:focus-visible{outline:2px solid var(--vscode-focusBorder);outline-offset:2px}button:disabled{opacity:.55;cursor:wait}.toolbar{position:sticky;top:0;z-index:1;display:flex;align-items:center;gap:8px;padding:10px 16px;background:var(--vscode-titleBar-activeBackground,var(--vscode-sideBar-background));border-bottom:1px solid var(--vscode-panel-border);flex-wrap:wrap}.toolbar strong{margin-right:12px}.primary,button[type=submit]{background:var(--vscode-button-background);color:var(--vscode-button-foreground)}.primary:hover,button[type=submit]:hover{background:var(--vscode-button-hoverBackground)}.destination{margin-left:auto;color:var(--vscode-descriptionForeground)}.workspace{display:grid;grid-template-columns:220px minmax(0,1fr);min-height:calc(100vh - 100px)}nav{background:var(--vscode-sideBar-background);border-right:1px solid var(--vscode-panel-border);padding:16px 8px}nav small{display:block;padding:0 10px 12px;color:var(--vscode-descriptionForeground)}nav button{display:block;text-align:left;width:100%;margin-bottom:4px;background:transparent;border-color:transparent;padding:8px 10px}nav button[aria-pressed=true]{background:var(--vscode-list-activeSelectionBackground);color:var(--vscode-list-activeSelectionForeground)}main{padding:24px 30px;max-width:1250px;min-width:0}h1{font-size:23px;line-height:1.25;font-weight:600;margin:0 0 6px}h2{font-size:14px;font-weight:600;margin:0;padding:13px 18px;border-bottom:1px solid var(--vscode-panel-border);background:var(--vscode-sideBar-background)}p{color:var(--vscode-descriptionForeground);margin:0 0 22px}.device-toolbar{display:flex;gap:8px;flex-wrap:wrap;margin-bottom:20px}form{border:1px solid var(--vscode-panel-border);border-radius:7px;overflow:hidden;margin-bottom:20px}.fields{display:grid;grid-template-columns:repeat(auto-fit,minmax(220px,1fr));gap:14px 20px;padding:16px 18px}.fields:empty{display:none}.field label{display:block;margin-bottom:5px;color:var(--vscode-descriptionForeground)}input:not([type=checkbox]),select,textarea{width:100%;min-height:30px;padding:5px 8px;color:var(--vscode-input-foreground);background:var(--vscode-input-background);border:1px solid var(--vscode-input-border,var(--vscode-panel-border));border-radius:4px}textarea{resize:vertical}.check{display:flex;align-items:center;gap:8px;grid-column:1/-1}.form-footer{padding:12px 18px;display:flex;gap:12px;align-items:center;border-top:1px solid var(--vscode-panel-border)}.form-status{color:var(--vscode-descriptionForeground)}.result{padding:15px 18px;margin:0;max-height:480px;overflow:auto;border-top:1px solid var(--vscode-panel-border);font:12px/1.6 var(--vscode-editor-font-family,monospace);white-space:pre-wrap;overflow-wrap:anywhere}.console{position:sticky;bottom:0;background:var(--vscode-panel-background,var(--vscode-editor-background));border-top:1px solid var(--vscode-panel-border)}.console summary{padding:8px 16px;cursor:pointer}#build-console{height:220px;overflow:auto;margin:0;padding:12px 16px;white-space:pre-wrap;overflow-wrap:anywhere;font:12px/1.5 var(--vscode-editor-font-family,monospace)}footer{padding:5px 16px;border-top:1px solid var(--vscode-panel-border);color:var(--vscode-descriptionForeground);overflow-wrap:anywhere}#activity{margin-left:auto}[hidden]{display:none!important}@media(max-width:700px){.workspace{grid-template-columns:1fr}nav{display:flex;overflow:auto;padding:6px;border-right:0}nav small{display:none}nav button{white-space:nowrap;width:auto}main{padding:18px 12px}.destination{display:none}.fields{grid-template-columns:1fr}}
</style></head><body><div class="toolbar"><strong>◈ Blackburn</strong><button class="primary" data-command="buildAndRun" aria-label="Build and run on simulator">▶ Run</button><button data-command="runTests">◇ Test</button><button data-command="startLivePreview">◉ Live Preview</button><button data-command="launchWaylandSimulator">Wayland Simulator</button><button data-command="generateIdeConfig">IDE Setup</button><span class="destination" id="project-badge">iOS Simulator</span><span id="activity" role="status" aria-live="polite">Ready</span></div><div class="workspace"><nav aria-label="Workspace navigator"><small>Xcode Workspace</small>${navigation}</nav><main>${pages}</main></div><details class="console" id="console-drawer"><summary>Build console</summary><pre id="build-console" role="log" aria-live="polite"></pre></details><footer id="workspace-dir">${escapeHtml(projectDir)}</footer><script nonce="${nonce}">
'use strict';
const vscode = acquireVsCodeApi();
const activeRequests = new Map(); let sequence = 0;
function openSection(section) {
 const target = document.getElementById('section-' + section); if (!target) return;
 document.querySelectorAll('main > section').forEach(el => { el.hidden = el !== target; });
 document.querySelectorAll('[data-section]').forEach(el => el.setAttribute('aria-pressed', String(el.dataset.section === section)));
 vscode.setState({section});
}
function log(value) {
 const el = document.getElementById('build-console'); el.textContent = (el.textContent + value).slice(-200000); el.scrollTop = el.scrollHeight;
 document.getElementById('console-drawer').open = true;
}
document.querySelectorAll('[data-section]').forEach(el => el.addEventListener('click', () => openSection(el.dataset.section)));
document.querySelectorAll('[data-command]').forEach(el => el.addEventListener('click', () => vscode.postMessage({type:'command', command:el.dataset.command})));
const initForm = document.querySelector('form[data-action="projectInit"]');
if (initForm) {
 const nameInput = initForm.querySelector('[name="$name"]'), bundleInput = initForm.querySelector('[name="bundle-id"]');
 let customBundle = false;
 if (bundleInput) bundleInput.addEventListener('input', () => { customBundle = true; });
 if (nameInput && bundleInput) nameInput.addEventListener('input', () => {
  if (customBundle) return;
  const clean = nameInput.value.replace(/[^A-Za-z0-9.-]+/g, '') || 'MyApp';
  bundleInput.value = 'com.example.' + clean;
 });
}
document.querySelectorAll('form[data-action]').forEach(form => form.addEventListener('submit', event => {
 event.preventDefault(); if (form.querySelector('button').disabled) return;
 const values = {}; form.querySelectorAll('[name]').forEach(el => { values[el.name] = el.type === 'checkbox' ? el.checked : el.value; });
 const requestId = String(++sequence); activeRequests.set(requestId, form);
 form.querySelector('button').disabled = true; form.querySelector('.form-status').textContent = 'Working…';
 vscode.postMessage({type:'action', action:form.dataset.action, values, requestId});
}));
function applyProjectInfo(info, dir) {
 const d = typeof dir === 'string' ? dir : '';
 const footer = document.getElementById('workspace-dir'); if (footer && d) footer.textContent = d;
 const hasProject = Boolean(info && (info.ProjectYML || info.Xcodeproj || info.Workspace || info.SwiftPM || info.BundleID));
 const name = hasProject && typeof info.Name === 'string' && info.Name ? info.Name : '';
 const bundleId = hasProject && typeof info.BundleID === 'string' && info.BundleID ? info.BundleID : '';
 const badge = document.getElementById('project-badge');
 if (badge) badge.textContent = hasProject ? [name, bundleId].filter(Boolean).join(' · ') || 'iOS Project' : 'Empty folder · New iOS Project';
 const setVal = (actionId, fieldName, val) => {
  if (!val) return;
  const el = document.querySelector('form[data-action="' + actionId + '"] [name="' + fieldName + '"]');
  if (el && el.type !== 'checkbox') el.value = val;
 };
 if (d) setVal('projectInit', 'dir', d);
 if (!hasProject) return;
 const cleanName = name.replace(/[^A-Za-z0-9]+/g, '') || 'App';
 ['projectEffective', 'lsp', 'archive'].forEach(id => setVal(id, 'scheme', name));
 ['projectSet', 'signingSync', 'simPush', 'simPrivacy', 'simSuite', 'logs', 'debugLaunch'].forEach(id => setVal(id, 'bundle-id', bundleId));
 setVal('projectSet', 'display-name', info.DisplayName || name);
 setVal('projectSet', 'version', info.MarketingVersion);
 setVal('projectSet', 'build-number', info.BuildNumber);
 setVal('projectSet', 'team', info.TeamID);
 setVal('projectSet', 'deployment-target', info.DeploymentTarget);
 setVal('projectSet', 'signing-style', info.SigningStyle);
 setVal('targetAdd', 'name', cleanName + 'Widget');
 if (bundleId) { setVal('targetAdd', 'bundle-id', bundleId + '.widget'); setVal('targetAdd', 'app-group', 'group.' + bundleId); }
 setVal('crashList', 'app', name);
}
window.addEventListener('message', event => {
 const message = event.data; if (!message || typeof message !== 'object') return;
 if (message.type === 'section') openSection(message.section);
 if (message.type === 'projectInfo') applyProjectInfo(message.info, message.dir);
 if (message.type === 'progress') { log(String(message.text)); document.getElementById('activity').textContent = 'Working…'; }
 if (message.type === 'result') {
  const form = activeRequests.get(message.requestId); if (!form) return; activeRequests.delete(message.requestId);
  form.querySelector('button').disabled = false;
  form.querySelector('.form-status').textContent = message.error ? 'Failed — see details' : 'Completed';
  const result = form.querySelector('.result'); result.hidden = false; result.textContent = String(message.text);
  document.getElementById('activity').textContent = message.error ? 'Failed' : 'Ready';
 }
 if (message.type === 'notice') { log(String(message.text) + '\\n'); document.getElementById('activity').textContent = message.error ? 'Failed' : 'Ready'; }
});
const state = vscode.getState(); if (state && state.section) openSection(state.section);
vscode.postMessage({type:'ready'});
</script></body></html>`;
}
