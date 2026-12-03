import * as vscode from 'vscode';
import * as fs from 'node:fs/promises';
import * as os from 'node:os';
import * as path from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { randomBytes } from 'node:crypto';
import type { BlackburnCli, StreamHandle, BinaryStreamHandle } from './blackburnCli';
import { parseJsonOutput, redactSecrets } from './blackburnCli';
import { escapeHtml } from './webviewHtml';

export class FrameParser {
  private pending: Buffer = Buffer.alloc(0);
  private header?: number[];

  push(chunk: Buffer): Array<{ data: Buffer; outWidth: number; outHeight: number; pixelWidth: number; pixelHeight: number }> {
    this.pending = Buffer.concat([this.pending, chunk]);
    const frames = [];
    while (true) {
      if (!this.header) {
        const end = this.pending.indexOf(10);
        if (end < 0) {
          if (this.pending.length > 128) throw new Error('Invalid FRAME header');
          break;
        }
        const raw = this.pending.subarray(0, end).toString('utf8');
        if (end > 128 || !/^FRAME [0-9]+ [0-9]+ [0-9]+ [0-9]+ [0-9]+$/.test(raw)) throw new Error('Invalid FRAME header');
        const values = raw.split(' ').slice(1).map(Number);
        if (values.some(n => !Number.isSafeInteger(n) || n <= 0) || values[0] > 8 * 1024 * 1024) throw new Error('Invalid FRAME size');
        this.header = values;
        this.pending = this.pending.subarray(end + 1);
      }
      const [length, outWidth, outHeight, pixelWidth, pixelHeight] = this.header;
      if (this.pending.length < length) break;
      frames.push({ data: this.pending.subarray(0, length), outWidth, outHeight, pixelWidth, pixelHeight });
      this.pending = this.pending.subarray(length);
      this.header = undefined;
    }
    return frames;
  }
}

export function renderLivePreviewHtml(nonce: string, projectDir: string): string {
  if (!/^[a-zA-Z0-9]+$/.test(nonce)) throw new Error('Invalid CSP nonce');
  return `<!DOCTYPE html><html lang="en"><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width, initial-scale=1.0"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:; style-src 'unsafe-inline'; script-src 'nonce-${nonce}'"><title>Blackburn: Live UI Preview</title><style>
*{box-sizing:border-box}
body{margin:0;height:100vh;overflow:hidden;color:#f5f5f7;background:#111114;font:12px/1.4 -apple-system,BlinkMacSystemFont,"SF Pro Text","Helvetica Neue",system-ui,sans-serif;display:flex;flex-direction:column;-webkit-font-smoothing:antialiased}
button{cursor:pointer;font:inherit;border:0;margin:0;color:inherit;background:transparent;outline:none}
button:focus-visible{box-shadow:0 0 0 2px #0a84ff}
.titlebar{position:sticky;top:0;z-index:4;height:38px;flex:none;display:flex;align-items:center;justify-content:space-between;gap:10px;padding:0 14px;background:rgba(28,28,32,0.88);backdrop-filter:blur(22px) saturate(160%);border-bottom:1px solid rgba(255,255,255,0.08)}
.device-heading{display:inline-flex;align-items:center;gap:8px;min-width:0}
.sim-glyph{width:9px;height:14px;flex:none;border-radius:2.5px;border:1.5px solid rgba(255,255,255,0.72);box-shadow:inset 0 -2px 0 rgba(255,255,255,0.32);display:inline-block}
.device-heading strong{font-size:12px;font-weight:600;color:#f5f5f7;letter-spacing:-0.01em;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.device-res{font-size:11px;color:#8e8e93;font-variant-numeric:tabular-nums;white-space:nowrap}
.device-res:empty{display:none}
@keyframes apple-spin{from{transform:rotate(0deg)}to{transform:rotate(360deg)}}
@keyframes apple-pulse{0%,100%{opacity:1;transform:scale(1)}50%{opacity:.45;transform:scale(.82)}}
.status{display:inline-flex;align-items:center;gap:6px;padding:3px 9px;border-radius:999px;font-size:11px;font-weight:500;background:rgba(255,255,255,0.06);border:1px solid rgba(255,255,255,0.09);color:#98989d;white-space:nowrap}
.status::before{content:"";width:6.5px;height:6.5px;border-radius:50%;background:#6e6e73;flex:none}
.status[data-state="building"]{color:#ffd60a;border-color:rgba(255,214,10,0.28);background:rgba(255,214,10,0.10)}
.status[data-state="building"]::before{width:8.5px;height:8.5px;background:transparent;border:1.5px solid rgba(255,214,10,0.28);border-top-color:#ffd60a;box-shadow:none;animation:apple-spin .75s linear infinite}
.status[data-state="watching"]{color:#30d158;border-color:rgba(48,209,88,0.28);background:rgba(48,209,88,0.10)}
.status[data-state="watching"]::before{background:#30d158;box-shadow:0 0 8px rgba(48,209,88,0.65);animation:apple-pulse 2.2s ease-in-out infinite}
.status[data-state="error"]{color:#ff453a;border-color:rgba(255,69,58,0.34);background:rgba(255,69,58,0.12)}
.status[data-state="error"]::before{background:#ff453a;box-shadow:0 0 8px rgba(255,69,58,0.65)}
.error-banner{margin:8px 14px 0;padding:8px 12px;border-radius:10px;border:1px solid rgba(255,69,58,0.40);background:rgba(255,69,58,0.12);color:#ff6961;white-space:pre-wrap;overflow-wrap:anywhere;font:11.5px/1.45 var(--vscode-editor-font-family,ui-monospace,SFMono-Regular,monospace);max-height:96px;overflow:auto;flex:none}
.stage{flex:1;display:flex;flex-direction:column;align-items:center;justify-content:center;padding:10px 18px 8px;gap:10px;min-height:0;background:radial-gradient(ellipse at 50% 42%,#24252a 0%,#161619 60%,#101012 100%)}
.bezel{position:relative;padding:9px;border-radius:49px;background:linear-gradient(145deg,#76736d 0%,#494743 16%,#2d2c2a 48%,#5a5752 84%,#807c75 100%);box-shadow:0 24px 56px rgba(0,0,0,0.72),0 6px 18px rgba(0,0,0,0.48),inset 0 1px 0.5px rgba(255,255,255,0.44),inset 0 -1px 0.5px rgba(0,0,0,0.65);display:inline-flex;align-items:center;justify-content:center;transition:border-radius .2s ease}
.bezel-inner{padding:4px;border-radius:42px;background:#050507;box-shadow:inset 0 0 0 1px rgba(255,255,255,0.08);transition:border-radius .2s ease}
.hw-btn{position:absolute;padding:0;margin:0;border:0;min-width:0;min-height:0;border-radius:2px;background:linear-gradient(90deg,#4c4944,#77736d)}
.hw-action{left:-3px;top:92px;width:3px;height:20px;border-radius:2px 0 0 2px;pointer-events:none}
.hw-vol-up{left:-3px;top:128px;width:3px;height:36px;border-radius:2px 0 0 2px;pointer-events:none}
.hw-vol-dn{left:-3px;top:174px;width:3px;height:36px;border-radius:2px 0 0 2px;pointer-events:none}
.hw-side{right:-3.5px;top:142px;width:3.5px;height:58px;border-radius:0 2px 2px 0;background:linear-gradient(90deg,#6e6b65,#89857e);box-shadow:1px 0 2px rgba(0,0,0,0.5)}
.hw-side:hover{background:linear-gradient(90deg,#8b8882,#a8a49c)}
.bezel.landscape{border-radius:44px}
.bezel.landscape .bezel-inner{border-radius:37px}
.bezel.landscape .screen{border-radius:34px}
.bezel.landscape .hw-action{left:92px;top:auto;bottom:-3px;width:20px;height:3px;border-radius:0 0 2px 2px}
.bezel.landscape .hw-vol-up{left:128px;top:auto;bottom:-3px;width:36px;height:3px;border-radius:0 0 2px 2px}
.bezel.landscape .hw-vol-dn{left:174px;top:auto;bottom:-3px;width:36px;height:3px;border-radius:0 0 2px 2px}
.bezel.landscape .hw-side{right:auto;left:142px;top:-3.5px;width:58px;height:3.5px;border-radius:2px 2px 0 0;background:linear-gradient(180deg,#89857e,#6e6b65);box-shadow:0 -1px 2px rgba(0,0,0,0.5)}
.screen{position:relative;height:min(calc(100vh - 176px),690px);aspect-ratio:var(--screen-ar,0.459954);max-width:calc(100vw - 60px);max-height:calc((100vw - 60px) / var(--screen-ar,0.459954));border-radius:39px;overflow:hidden;background:#000;display:flex;align-items:center;justify-content:center;box-shadow:inset 0 0 0 1px rgba(255,255,255,0.05)}
.screen{user-select:none;-webkit-user-select:none;touch-action:none}
.screen img{display:block;width:100%;height:100%;object-fit:fill;transition:opacity .15s ease}
#preview-img{user-select:none;-webkit-user-drag:none;touch-action:none;cursor:pointer}
.screen img.stale{opacity:.48}
.screen-glare{position:absolute;inset:0;border-radius:inherit;pointer-events:none;box-shadow:inset 0 1px 0 rgba(255,255,255,0.16),inset 0 0 14px rgba(0,0,0,0.22);z-index:2}
.touch-dot{position:absolute;width:28px;height:28px;margin:-14px 0 0 -14px;border-radius:50%;background:rgba(255,255,255,0.26);border:1.5px solid rgba(255,255,255,0.72);box-shadow:0 2px 10px rgba(0,0,0,0.35);pointer-events:none;z-index:3}
.placeholder{padding:28px 22px;text-align:center;color:#8e8e93;display:flex;flex-direction:column;align-items:center;gap:8px;max-width:250px}
.placeholder-pill{width:76px;height:22px;border-radius:999px;background:#161618;border:1px solid rgba(255,255,255,0.08);margin-bottom:14px}
.placeholder strong{display:block;color:#f5f5f7;font-size:13px;font-weight:600;letter-spacing:-0.01em}
.placeholder span{font-size:11.5px;line-height:1.45;color:#8e8e93}
.apple-dock{display:inline-flex;align-items:center;gap:3px;padding:4px 6px;border-radius:999px;background:linear-gradient(180deg,rgba(48,48,54,0.86) 0%,rgba(28,28,32,0.92) 100%);backdrop-filter:blur(24px) saturate(180%);border:1px solid rgba(255,255,255,0.14);box-shadow:0 12px 28px rgba(0,0,0,0.48),inset 0 1px 0 rgba(255,255,255,0.16);max-width:100%}
.icon-btn{width:28px;height:28px;border-radius:50%;display:inline-flex;align-items:center;justify-content:center;color:rgba(245,245,247,0.88);transition:background .14s ease,color .14s ease,transform .08s ease}
.icon-btn:hover{background:rgba(255,255,255,0.13);color:#fff}
.icon-btn:active{transform:scale(0.90);background:rgba(255,255,255,0.18)}
.toggle-btn{width:auto;height:28px;padding:0 11px;gap:5px;border-radius:999px;font-size:11.5px;font-weight:600;letter-spacing:-0.01em;background:#0a84ff;color:#fff;box-shadow:0 2px 8px rgba(10,132,255,0.40),inset 0 1px 0 rgba(255,255,255,0.28)}
.toggle-btn:hover{background:#2494ff;color:#fff}
.toggle-btn[data-running="true"]{background:rgba(255,69,58,0.18);color:#ff6961;box-shadow:inset 0 0 0 1px rgba(255,69,58,0.38)}
.toggle-btn[data-running="true"]:hover{background:rgba(255,69,58,0.28);color:#ff7b74}
.toggle-btn[data-running="true"] .icon-play{display:none}
.toggle-btn:not([data-running="true"]) .icon-stop{display:none}
#rebuild-btn.spinning{color:#ffd60a;background:rgba(255,214,10,0.12)}
#rebuild-btn.spinning svg{animation:apple-spin .85s linear infinite}
.dock-sep{width:1px;height:16px;background:rgba(255,255,255,0.12);margin:0 3px;flex:none}
.appearance-pill{display:inline-flex;align-items:center;padding:2px;border-radius:999px;background:rgba(255,255,255,0.06);border:1px solid rgba(255,255,255,0.08);gap:2px}
.seg-btn{width:24px;height:24px;border-radius:50%;display:inline-flex;align-items:center;justify-content:center;color:rgba(245,245,247,0.70);transition:background .14s ease,color .14s ease,box-shadow .14s ease,transform .08s ease}
.seg-btn:hover{color:#fff;background:rgba(255,255,255,0.09)}
.seg-btn:active{transform:scale(0.92)}
.seg-btn.active{background:rgba(255,255,255,0.18);color:#fff;box-shadow:0 1px 4px rgba(0,0,0,0.35),inset 0 1px 0 rgba(255,255,255,0.18)}
.meta{padding:2px 10px;border-radius:999px;background:rgba(255,255,255,0.05);border:1px solid rgba(255,255,255,0.07);font-size:11px;color:#b0b0b6;text-align:center;max-width:440px;overflow-wrap:anywhere}
.meta:empty{display:none}
footer{padding:4px 14px;border-top:1px solid rgba(255,255,255,0.06);background:#111114;color:#6e6e73;font-size:11px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;flex:none}
[hidden]{display:none!important}
</style></head><body><header class="titlebar"><div class="device-heading"><span class="sim-glyph" aria-hidden="true"></span><strong id="device-name">iPhone Simulator</strong><span id="device-res" class="device-res"></span></div><span id="preview-status" class="status" data-state="stopped" role="status" aria-live="polite">Idle</span></header><div id="preview-error" class="error-banner" role="alert" hidden></div><main class="stage"><div id="preview-bezel" class="bezel"><span class="hw-btn hw-action" aria-hidden="true"></span><span class="hw-btn hw-vol-up" aria-hidden="true"></span><span class="hw-btn hw-vol-dn" aria-hidden="true"></span><button type="button" class="hw-btn hw-side" data-cmd="button-lock" aria-label="Side Lock Button" title="Side Button (Lock / Wake)"></button><div class="bezel-inner"><div id="preview-screen" class="screen"><img id="preview-img" draggable="false" alt="Live iOS Simulator preview" hidden><div id="preview-placeholder" class="placeholder"><span class="placeholder-pill" aria-hidden="true"></span><strong>SwiftUI &amp; UIKit Simulator</strong><span>Press Play to stream live frames, or edit any Swift file for instant hot reload.</span></div><div class="screen-glare" aria-hidden="true"></div><div id="touch-dot" class="touch-dot" hidden></div></div></div></div><div class="apple-dock" role="toolbar" aria-label="Simulator Controls"><button id="toggle-btn" class="icon-btn toggle-btn primary" type="button" data-running="false" aria-label="Start Preview" title="Start Live Preview"><svg class="icon-play" width="12" height="12" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="M4.5 3.1a.75.75 0 0 1 1.15-.63l7.35 4.9a.75.75 0 0 1 0 1.26l-7.35 4.9A.75.75 0 0 1 4.5 12.9V3.1z"></path></svg><svg class="icon-stop" width="11" height="11" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><rect x="3.5" y="3.5" width="9" height="9" rx="2"></rect></svg><span id="toggle-label">Start</span></button><button id="rebuild-btn" type="button" class="icon-btn" data-cmd="rebuild" aria-label="Rebuild" title="Clean Rebuild &amp; Relaunch"><svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M13.2 7.2a5.2 5.2 0 1 1-1.35-3.4"></path><path d="M13.5 2.4v2.6h-2.6"></path></svg></button><span class="dock-sep" aria-hidden="true"></span><button type="button" class="icon-btn" data-cmd="rotate-left" aria-label="Rotate Left" title="Rotate Left (Ctrl/Cmd + Left)"><svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.55" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4.2 5.4A5 5 0 1 1 3.1 9"></path><path d="M3.5 2.7v2.8h2.8"></path><rect x="6.2" y="6.3" width="3.8" height="5" rx="1"></rect></svg></button><button type="button" class="icon-btn" data-cmd="rotate-right" aria-label="Rotate Right" title="Rotate Right (Ctrl/Cmd + Right)"><svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.55" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M11.8 5.4A5 5 0 1 0 12.9 9"></path><path d="M12.5 2.7v2.8H9.7"></path><rect x="6" y="6.3" width="3.8" height="5" rx="1"></rect></svg></button><button type="button" class="icon-btn" data-cmd="button-home" aria-label="Home" title="Home"><svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.55" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M2.5 7.4 8 2.8l5.5 4.6"></path><path d="M4.1 6.4V13a.8.8 0 0 0 .8.8h6.2a.8.8 0 0 0 .8-.8V6.4"></path></svg></button><button type="button" class="icon-btn" data-cmd="button-lock" aria-label="Lock" title="Lock / Side Button"><svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.55" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3.5" y="7.2" width="9" height="6.3" rx="1.6"></rect><path d="M5.5 7.2V5.3a2.5 2.5 0 0 1 5 0v1.9"></path></svg></button><button type="button" class="icon-btn" data-cmd="snapshot" aria-label="Snapshot" title="Capture PNG Snapshot"><svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.55" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M2.4 5.8a1.4 1.4 0 0 1 1.4-1.4h1.3l.9-1.3h4l.9 1.3h1.3a1.4 1.4 0 0 1 1.4 1.4v5.8a1.4 1.4 0 0 1-1.4 1.4H3.8a1.4 1.4 0 0 1-1.4-1.4V5.8z"></path><circle cx="8" cy="8.7" r="2.1"></circle></svg></button><span class="dock-sep" aria-hidden="true"></span><div class="appearance-pill" role="group" aria-label="Appearance"><button id="light-btn" type="button" class="seg-btn" data-cmd="appearance-light" aria-label="Light Mode" title="Light Appearance"><svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.55" stroke-linecap="round" aria-hidden="true"><circle cx="8" cy="8" r="2.7"></circle><path d="M8 2.1v1.3M8 12.6v1.3M2.1 8h1.3M12.6 8h1.3M3.8 3.8l.9.9M11.3 11.3l.9.9M12.2 3.8l-.9.9M4.7 11.3l-.9.9"></path></svg></button><button id="dark-btn" type="button" class="seg-btn" data-cmd="appearance-dark" aria-label="Dark Mode" title="Dark Appearance"><svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.55" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12.8 9.8A4.9 4.9 0 0 1 6.2 3.2a5.2 5.2 0 1 0 6.6 6.6z"></path></svg></button></div><button type="button" class="icon-btn" data-cmd="launchWayland" aria-label="Wayland Window" title="Open Native Wayland Simulator"><svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.55" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="2.3" y="3.2" width="11.4" height="9.6" rx="1.8"></rect><path d="M2.3 6.1h11.4"></path><path d="M6.8 8.3h3.2v3.2"></path><path d="M10 8.3 6.7 11.6"></path></svg></button></div><div id="preview-meta" class="meta"></div></main><footer id="preview-dir">${escapeHtml(projectDir)}</footer><script nonce="${nonce}">
'use strict';
const vscode = acquireVsCodeApi();
const toggleBtn = document.getElementById('toggle-btn');
const toggleLabelEl = document.getElementById('toggle-label');
const rebuildBtn = document.getElementById('rebuild-btn');
const statusEl = document.getElementById('preview-status');
const errEl = document.getElementById('preview-error');
const imgEl = document.getElementById('preview-img');
const placeholderEl = document.getElementById('preview-placeholder');
const metaEl = document.getElementById('preview-meta');
const bezelEl = document.getElementById('preview-bezel');
const screenEl = document.getElementById('preview-screen');
const deviceNameEl = document.getElementById('device-name');
const deviceResEl = document.getElementById('device-res');
const touchDotEl = document.getElementById('touch-dot');
const lightBtn = document.getElementById('light-btn');
const darkBtn = document.getElementById('dark-btn');
let isRunning = false;
function syncAspectRatio(w, h) {
  if (typeof w !== 'number' || typeof h !== 'number' || !Number.isFinite(w) || !Number.isFinite(h) || w <= 0 || h <= 0) return;
  const ar = w / h;
  if (screenEl && screenEl.style && typeof screenEl.style.setProperty === 'function') {
    screenEl.style.setProperty('--screen-ar', String(ar));
  }
  if (bezelEl && bezelEl.classList && typeof bezelEl.classList.toggle === 'function') {
    bezelEl.classList.toggle('landscape', w > h);
  }
  if (deviceResEl) {
    deviceResEl.textContent = Math.round(w) + ' × ' + Math.round(h);
  }
}
if (imgEl && typeof imgEl.addEventListener === 'function') {
  imgEl.addEventListener('load', () => {
    if (imgEl.naturalWidth > 0 && imgEl.naturalHeight > 0) syncAspectRatio(imgEl.naturalWidth, imgEl.naturalHeight);
  });
}
function showTouchDot(nx, ny, visible) {
  if (!touchDotEl) return;
  touchDotEl.hidden = !visible;
  if (visible && touchDotEl.style) {
    touchDotEl.style.left = (nx * 100).toFixed(2) + '%';
    touchDotEl.style.top = (ny * 100).toFixed(2) + '%';
  }
}
function setRunning(running) {
  isRunning = Boolean(running);
  if (toggleBtn.dataset) toggleBtn.dataset.running = isRunning ? 'true' : 'false';
  if (toggleLabelEl) toggleLabelEl.textContent = isRunning ? 'Stop' : 'Start';
  if (typeof toggleBtn.setAttribute === 'function') {
    toggleBtn.setAttribute('aria-label', isRunning ? 'Stop Preview' : 'Start Preview');
    toggleBtn.setAttribute('title', isRunning ? 'Stop Live Preview' : 'Start Live Preview');
  }
  toggleBtn.classList.toggle('primary', !isRunning);
}
if (typeof document.addEventListener === 'function') {
  document.addEventListener('keydown', e => {
    if (!(e.metaKey || e.ctrlKey) || e.altKey || e.shiftKey) return;
    if (e.key === 'ArrowLeft') { e.preventDefault?.(); vscode.postMessage({ type: 'rotate-left' }); }
    else if (e.key === 'ArrowRight') { e.preventDefault?.(); vscode.postMessage({ type: 'rotate-right' }); }
  });
}
toggleBtn.addEventListener('click', () => {
  vscode.postMessage({ type: isRunning ? 'stop' : 'start' });
});
document.querySelectorAll('[data-cmd]').forEach(btn => btn.addEventListener('click', () => {
  const cmd = btn.dataset.cmd;
  if (cmd === 'appearance-light' || cmd === 'appearance-dark') {
    const mode = cmd === 'appearance-light' ? 'light' : 'dark';
    lightBtn?.classList?.toggle('active', mode === 'light');
    darkBtn?.classList?.toggle('active', mode === 'dark');
    vscode.postMessage({ type: 'appearance', value: mode });
    return;
  }
  vscode.postMessage({ type: cmd });
}));
let dragging = false;
let lastMove = -Infinity;
let lastPointer;
function touch(phase, e) {
  const rect = imgEl.getBoundingClientRect();
  if (!rect.width || !rect.height) return;
  const clamp = value => Math.max(0, Math.min(1, value));
  const nx = clamp((e.clientX - rect.left) / rect.width);
  const ny = clamp((e.clientY - rect.top) / rect.height);
  showTouchDot(nx, ny, phase !== 'up');
  vscode.postMessage({ type: 'touch', phase, nx, ny });
}
for (const type of ['dragstart', 'mousedown', 'selectstart']) {
  imgEl.addEventListener(type, e => e.preventDefault?.());
}
imgEl.addEventListener('pointerdown', e => {
  if (e.button !== 0 || dragging) return;
  e.preventDefault?.();
  imgEl.setPointerCapture?.(e.pointerId);
  dragging = true;
  lastPointer = e;
  lastMove = -Infinity;
  touch('down', e);
});
imgEl.addEventListener('pointermove', e => {
  if (!dragging || e.pointerId !== lastPointer.pointerId) return;
  e.preventDefault?.();
  lastPointer = e;
  if (performance.now() - lastMove < 30) return;
  lastMove = performance.now();
  touch('move', e);
});
function endTouch(e = lastPointer) {
  if (!dragging || e.pointerId !== lastPointer.pointerId) return;
  e.preventDefault?.();
  dragging = false;
  if (imgEl.hasPointerCapture?.(e.pointerId)) imgEl.releasePointerCapture?.(e.pointerId);
  touch('up', e);
}
imgEl.addEventListener('pointerup', endTouch);
imgEl.addEventListener('pointercancel', endTouch);
imgEl.addEventListener('lostpointercapture', e => {
  if (e.pointerId === lastPointer?.pointerId) endTouch();
});
window.addEventListener('blur', () => endTouch());
window.addEventListener('message', event => {
  const msg = event.data;
  if (!msg || typeof msg !== 'object') return;
  if (msg.type === 'device') {
    if (deviceNameEl && typeof msg.name === 'string' && msg.name.trim()) deviceNameEl.textContent = msg.name.trim();
    return;
  }
  if (msg.type === 'running') {
    setRunning(msg.running);
    if (!msg.running && statusEl.dataset.state !== 'error') {
      statusEl.dataset.state = 'stopped';
      statusEl.textContent = 'Stopped';
      rebuildBtn?.classList?.toggle?.('spinning', false);
    }
    return;
  }
  if (msg.type === 'status') {
    statusEl.dataset.state = String(msg.state || 'watching');
    statusEl.textContent = String(msg.text || '');
    if (msg.state !== 'error') errEl.hidden = true;
    rebuildBtn?.classList?.toggle?.('spinning', msg.state === 'building');
    if (msg.state === 'building' && !imgEl.hidden) imgEl.classList.add('stale');
    return;
  }
  if (msg.type === 'liveFrame') {
    if (typeof msg.dataUrl !== 'string' || !msg.dataUrl.startsWith('data:image/jpeg;base64,')) return;
    if (typeof msg.width === 'number' && typeof msg.height === 'number') syncAspectRatio(msg.width, msg.height);
    imgEl.src = msg.dataUrl;
    imgEl.hidden = false;
    imgEl.classList.remove('stale');
    placeholderEl.hidden = true;
    const ack = () => vscode.postMessage({ type: 'frameAck' });
    if (typeof requestAnimationFrame === 'function') requestAnimationFrame(ack);
    else setTimeout(ack, 0);
    return;
  }
  if (msg.type === 'frame' || msg.type === 'meta') {
    if (typeof msg.dataUrl === 'string' && msg.dataUrl.startsWith('data:image/png;base64,')) {
      imgEl.src = msg.dataUrl;
      imgEl.hidden = false;
      imgEl.classList.remove('stale');
      placeholderEl.hidden = true;
    }
    errEl.hidden = true;
    errEl.textContent = '';
    statusEl.dataset.state = 'watching';
    statusEl.textContent = String(msg.text || 'Live');
    rebuildBtn?.classList?.toggle?.('spinning', false);
    const changed = Array.isArray(msg.changed) ? msg.changed.filter(x => x && x !== 'initial') : [];
    metaEl.textContent = msg.metaText !== undefined ? String(msg.metaText) : (changed.length ? 'Updated from: ' + changed.join(', ') : '');
    return;
  }
  if (msg.type === 'error') {
    errEl.textContent = String(msg.text || 'Build failed');
    errEl.hidden = false;
    statusEl.dataset.state = 'error';
    statusEl.textContent = 'Build failed';
    rebuildBtn?.classList?.toggle?.('spinning', false);
    if (!imgEl.hidden) imgEl.classList.add('stale');
  }
});
vscode.postMessage({ type: 'ready' });
</script></body></html>`;
}

export class LivePreviewPanel implements vscode.Disposable {
  private static current?: LivePreviewPanel;
  private subscriptions: vscode.Disposable[] = [];
  private panel: vscode.WebviewPanel;
  private cli: BlackburnCli;
  private dir: string;
  private mode: string;
  private activeMode: string;
  private onStateChange: () => void;
  private shotPath: string;
  private startupAbort?: AbortController;
  private startupDone: Promise<void> = Promise.resolve();
  private activeUdid?: string;
  private waitForLifecycle?: () => Promise<void>;
  private watcherHasShotOut = false;
  private stream?: StreamHandle;
  private liveStream?: BinaryStreamHandle;
  private frameParser = new FrameParser();
  private liveFrameInFlight = false;
  private pendingLiveFrame?: { dataUrl: string; width: number; height: number };
  private liveToken = 0;
  private loopToken = 0;
  private streamDone: Promise<void> = Promise.resolve();
  private running = false;
  private actionBusy = false;
  private disposed = false;
  private lastState: { statusState: string; statusText: string; dataUrl?: string; liveSize?: { width: number; height: number }; changed?: string[]; metaText?: string; deviceName?: string; error?: string } = {
    statusState: 'stopped',
    statusText: 'Idle'
  };

  private constructor(panel: vscode.WebviewPanel, cli: BlackburnCli, dir: string, mode: string, onStateChange: () => void, waitForLifecycle?: () => Promise<void>) {
    this.panel = panel;
    this.cli = cli;
    this.dir = dir;
    this.mode = mode;
    this.activeMode = mode;
    this.onStateChange = onStateChange;
    this.waitForLifecycle = waitForLifecycle;
    this.shotPath = path.join(os.tmpdir(), 'blackburn-preview-' + randomBytes(8).toString('hex') + '.png');
    panel.webview.html = renderLivePreviewHtml(randomBytes(24).toString('hex'), dir);
    this.subscriptions.push(panel.webview.onDidReceiveMessage((msg: unknown) => { void this.receive(msg); }));
    this.subscriptions.push(panel.onDidDispose(() => { this.cleanup(); }));
    void this.startLoop();
  }

  static isRunning(): boolean {
    return Boolean(this.current?.running);
  }

  static open(cli: BlackburnCli, dir: string, mode = 'local', onStateChange: () => void = () => {}, waitForLifecycle?: () => Promise<void>): void {
    const resolvedMode = mode === 'headless' ? 'headless' : 'local';
    if (this.current && (this.current.dir !== dir || this.current.mode !== resolvedMode)) {
      this.current.dispose();
    }
    if (this.current) {
      this.current.onStateChange = onStateChange;
      this.current.waitForLifecycle = waitForLifecycle;
      this.current.panel.reveal(vscode.ViewColumn.Beside, true);
      if (!this.current.running) void this.current.startLoop();
      return;
    }
    const panel = vscode.window.createWebviewPanel(
      'blackburn.livePreview',
      'Blackburn: Live UI Preview',
      { viewColumn: vscode.ViewColumn.Beside, preserveFocus: true },
      { enableScripts: true, localResourceRoots: [], retainContextWhenHidden: true }
    );
    this.current = new LivePreviewPanel(panel, cli, dir, resolvedMode, onStateChange, waitForLifecycle);
  }

  static stop(): Promise<void> {
    return this.current ? this.current.stopLoop() : Promise.resolve();
  }

  static close(): void {
    this.current?.dispose();
  }

  private post(payload: Record<string, unknown>): void {
    if (!this.disposed) void this.panel.webview.postMessage(payload);
  }

  private postRunning(running: boolean): void {
    this.post({ type: 'running', running });
  }

  private postStatus(state: string, text: string): void {
    this.lastState.statusState = state;
    this.lastState.statusText = text;
    if (state !== 'error') this.lastState.error = undefined;
    this.post({ type: 'status', state, text });
  }

  private postError(text: string): void {
    const safe = redactSecrets(text);
    this.lastState.statusState = 'error';
    this.lastState.statusText = 'Build failed';
    this.lastState.error = safe;
    this.post({ type: 'error', text: safe });
  }

  private async publishScreenshot(text: string, changed: string[] = [], metaText?: string, token = this.loopToken): Promise<void> {
    try {
      const buf = await fs.readFile(this.shotPath);
      if (this.disposed || this.loopToken !== token) return;
      if (buf.length > 0) {
        const dataUrl = 'data:image/png;base64,' + buf.toString('base64');
        this.lastState = { ...this.lastState, statusState: 'watching', statusText: text, dataUrl, changed, metaText, error: undefined };
        this.post({ type: 'frame', dataUrl, text, changed, metaText });
        return;
      }
    } catch {
      // Fall back to text status if no PNG frame was written yet.
    }
    if (!this.disposed && this.loopToken === token) this.postStatus('watching', text);
  }

  private extractDeviceName(status: Record<string, unknown>): string | undefined {
    const sims = Array.isArray(status.booted_simulators) ? status.booted_simulators : [];
    const targetUdid = typeof status.active_simulator === 'string' && status.active_simulator.trim()
      ? status.active_simulator.trim()
      : (typeof status.leased_simulator === 'string' ? status.leased_simulator.trim() : '');
    const match = targetUdid ? sims.find(s => s && typeof s === 'object' && (s as Record<string, unknown>).udid === targetUdid) as Record<string, unknown> | undefined : undefined;
    const raw = match && typeof match.name === 'string' ? match.name.trim() : '';
    if (!raw) return undefined;
    return raw.replace(/\s*\((?:blackburn|macbox)[^)]*\)\s*$/i, '').trim() || raw;
  }

  private async ensureSimulatorReady(token?: number, signal?: AbortSignal): Promise<{ mode: string; udid?: string }> {
    const check = () => {
      if (signal?.aborted || this.disposed || (token !== undefined && this.loopToken !== token)) throw new Error('Operation cancelled');
    };
    check();
    if (this.waitForLifecycle) {
      let abort: (() => void) | undefined;
      try {
        await Promise.race([
          this.waitForLifecycle(),
          new Promise<never>((_, reject) => {
            abort = () => reject(new Error('Operation cancelled'));
            signal?.addEventListener('abort', abort, { once: true });
            if (signal?.aborted) abort();
          })
        ]);
      } finally { if (abort) signal?.removeEventListener('abort', abort); }
      check();
    }
    const readStatus = async (): Promise<Record<string, unknown>> => {
      try {
        const parsed = parseJsonOutput(await this.cli.run(['status', '--json'], this.dir, {}, signal));
        check();
        return parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? parsed as Record<string, unknown> : {};
      } catch { check(); return {}; }
    };
    let status = await readStatus();
    const starting = () => {
      const op = status.active_operation;
      return op && typeof op === 'object' && 'command' in op && typeof op.command === 'string' && (op.command.startsWith('up') || op.command.startsWith('sim up'));
    };
    for (let i = 0; starting(); i++) {
      if (i >= 120) throw new Error('Timed out waiting for Blackburn startup.');
      this.postStatus('building', 'Waiting for Blackburn startup…');
      await delay(500, undefined, { signal });
      check();
      status = await readStatus();
    }
    check();
    if (status.vm_state === 'paused') throw new Error('macOS VM is paused; resume it first.');
    let udid: string | undefined;
    if (status.vm_state === 'running' || status.vm_state === 'reachable') {
      this.activeMode = typeof status.running_mode === 'string' && status.running_mode ? status.running_mode : this.mode;
      const leased = typeof status.leased_simulator === 'string' ? status.leased_simulator.trim() : '';
      const active = typeof status.active_simulator === 'string' ? status.active_simulator.trim() : '';
      const bootedList = Array.isArray(status.booted_simulators) ? status.booted_simulators : undefined;
      const isObservedBooted = (active !== '' && active === leased) || (bootedList !== undefined && bootedList.some(s => s && typeof s === 'object' && (s as Record<string, unknown>).udid === leased));
      if (leased !== '' && status.stage === 'SIM_READY' && isObservedBooted) udid = leased;
      else {
        this.postStatus('building', 'Booting simulator in ' + this.activeMode + ' mode…');
        const simOut = await this.cli.run(['sim', 'up'], this.dir, {}, signal);
        check();
        const lines = simOut.trim().split(/\r?\n/).map(line => line.trim()).filter(Boolean);
        udid = lines.find(line => /^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i.test(line))
          || lines.filter(line => /^[A-Za-z0-9]+(?:-[A-Za-z0-9]+)*$/.test(line)).at(-1);
        status = await readStatus();
      }
    } else {
      this.activeMode = this.mode;
      this.postStatus('building', 'Booting iOS Simulator (' + this.mode + ')…');
      await this.cli.run(['up', '--mode=' + this.mode, '--wait=simulator'], this.dir, {}, signal);
      check();
      status = await readStatus();
    }
    check();
    udid = udid || (typeof status.active_simulator === 'string' && status.active_simulator.trim()) || (typeof status.leased_simulator === 'string' && status.leased_simulator.trim()) || undefined;
    const deviceName = this.extractDeviceName(status);
    if (deviceName) {
      this.lastState.deviceName = deviceName;
      this.post({ type: 'device', name: deviceName });
    }
    this.activeUdid = udid;
    return { mode: this.activeMode, udid: this.activeUdid };
  }

  private postMeta(metaText: string | undefined, changed: string[]): void {
    this.lastState.metaText = metaText;
    this.lastState.changed = changed;
    this.post({ type: 'meta', text: this.lastState.statusText, metaText, changed });
  }

  private sendLiveFrame(dataUrl: string, width?: number, height?: number): void {
    this.liveFrameInFlight = true;
    this.lastState.dataUrl = dataUrl;
    if (width && height) this.lastState.liveSize = { width, height };
    this.post({
      type: 'liveFrame',
      dataUrl,
      ...(width && height ? { width, height } : {})
    });
  }

  private handleLiveChunk(chunk: Buffer): void {
    try {
      for (const frame of this.frameParser.push(chunk)) {
        const next = {
          dataUrl: 'data:image/jpeg;base64,' + frame.data.toString('base64'),
          width: frame.outWidth,
          height: frame.outHeight
        };
        if (this.liveFrameInFlight) this.pendingLiveFrame = next;
        else this.sendLiveFrame(next.dataUrl, next.width, next.height);
      }
    } catch (err) {
      this.stopLiveStream();
      this.postError(err instanceof Error ? err.message : String(err));
    }
  }

  private stopLiveStream(): void {
    this.liveToken++;
    this.liveStream?.stop();
    this.liveStream = undefined;
    this.liveFrameInFlight = false;
    this.pendingLiveFrame = undefined;
    this.frameParser = new FrameParser();
  }

  private async startLoop(): Promise<void> {
    if (this.disposed || this.running || this.actionBusy) return;
    if (!vscode.workspace.isTrusted) {
      this.postError('Trust this workspace before running Blackburn.');
      return;
    }
    const token = ++this.loopToken;
    this.running = true;
    this.onStateChange();
    this.postRunning(true);
    this.postStatus('building', 'Checking macOS VM & Simulator…');
    const startupAbort = new AbortController();
    this.startupAbort = startupAbort;
    this.startupDone = (async () => {
      await this.streamDone;
      await this.ensureSimulatorReady(token, startupAbort.signal);
    })().finally(() => {
      if (this.startupAbort === startupAbort) this.startupAbort = undefined;
    });
    try {
      await this.startupDone;
    } catch (err) {
      if (startupAbort.signal.aborted || this.disposed || this.loopToken !== token) { this.running = false; return; }
      this.stopLiveStream();
      this.running = false;
      this.onStateChange();
      this.postRunning(false);
      this.postError(err instanceof Error ? err.message : String(err));
      return;
    }
    if (startupAbort.signal.aborted || this.disposed || this.loopToken !== token) { this.running = false; return; }
    const activeMode = this.activeMode;
    this.postStatus('watching', 'Starting Live Preview (' + activeMode + ')…');
    const useLiveStream = typeof (this.cli as { spawnBinary?: unknown }).spawnBinary === 'function';
    if (useLiveStream && !this.liveStream) {
      this.frameParser = new FrameParser();
      const liveToken = ++this.liveToken;
      this.liveStream = this.cli.spawnBinary(
        ['sim', 'stream', '--fps=24', '--max-width=420', '--quality=75', ...(this.activeUdid ? ['--udid=' + this.activeUdid] : [])], this.dir,
        chunk => { if (!this.disposed && this.liveToken === liveToken) this.handleLiveChunk(chunk); },
        (code, _signal, err) => {
          if (this.liveToken !== liveToken) return;
          this.liveToken++;
          this.liveStream = undefined;
          this.liveFrameInFlight = false;
          this.pendingLiveFrame = undefined;
          this.frameParser = new FrameParser();
          if (err || (code !== null && code !== 0)) this.postError(err ? err.message : 'Live simulator stream exited with code ' + code);
        }
      );
    }
    let streamExited!: () => void;
    this.streamDone = new Promise(resolve => { streamExited = resolve; });
    this.watcherHasShotOut = !useLiveStream;
    this.stream = this.cli.spawnStream(
      ['preview', '--dir=' + this.dir, ...(this.activeUdid ? ['--udid=' + this.activeUdid] : []), '--json', '--initial', ...(useLiveStream ? ['--poll=80ms', '--debounce=100ms'] : ['--shot-out=' + this.shotPath, '--poll=150ms', '--debounce=150ms'])],
      this.dir,
      line => { void this.handleEventLine(token, line); },
      (code, _signal, err) => {
        streamExited();
        if (this.loopToken !== token) return;
        this.stream = undefined;
        this.stopLiveStream();
        this.running = false;
        this.onStateChange();
        this.postRunning(false);
        if (err) this.postError(err.message);
        else if (code !== null && code !== 0) this.postError('Preview watcher exited with code ' + code);
        else this.postStatus('stopped', 'Stopped');
      }
    );
  }

  private async handleEventLine(token: number, line: string): Promise<void> {
    if (this.disposed || this.loopToken !== token) return;
    let ev: Record<string, unknown>;
    try {
      ev = JSON.parse(line) as Record<string, unknown>;
    } catch {
      return;
    }
    const kind = String(ev.Kind || '');
    const changed = Array.isArray(ev.Changed) ? ev.Changed.map(v => String(v)) : [];
    if (kind === 'ready') {
      this.postStatus('watching', 'Watching (' + this.activeMode + ')…');
      return;
    }
    if (kind === 'changed') {
      const files = changed.filter(f => f !== 'initial');
      this.postStatus('building', files.length ? 'Rebuilding ' + files.join(', ') + '…' : String(ev.Message || 'Building initial preview…'));
      return;
    }
    if (kind === 'built') {
      const files = changed.filter(f => f !== 'initial');
      const duration = typeof ev.DurationMs === 'number' ? ev.DurationMs : 0;
      const durStr = duration > 0 ? (duration < 1000 ? duration + 'ms' : (duration / 1000).toFixed(1) + 's') : '';
      const time = new Date().toLocaleTimeString();
      let text = 'Live (' + this.activeMode + ') · ' + time;
      let metaText: string | undefined;
      if (ev.Mode === 'hot-reload') {
        const rebound = typeof ev.ReboundSymbols === 'number' ? ev.ReboundSymbols : 0;
        text = 'Hot Reload (' + this.activeMode + ') · ' + (durStr || time);
        metaText = '⚡ Hot reloaded' + (rebound > 0 ? ' (' + rebound + ' symbols)' : '') + (files.length ? ' from: ' + files.join(', ') : '');
      } else if (ev.Mode === 'rebuild') {
        if (durStr) text = 'Rebuilt (' + this.activeMode + ') · ' + durStr;
        if (typeof ev.FallbackReason === 'string' && ev.FallbackReason.trim()) {
          metaText = 'Rebuilt (' + ev.FallbackReason + ')' + (files.length ? ': ' + files.join(', ') : '');
        }
      }
      if (this.liveStream) {
        this.postStatus('watching', text);
        this.postMeta(metaText, changed);
        this.liveStream.write('PING\n');
      } else {
        if (!this.watcherHasShotOut) await this.cli.run(['sim', 'shot', this.shotPath], this.dir).catch(() => {});
        await this.publishScreenshot(text, changed, metaText, token);
      }
      return;
    }
    if (kind === 'error') {
      this.postError(String(ev.Error || ev.Message || 'Build failed'));
    }
  }

  private stopLoop(): Promise<void> {
    this.startupAbort?.abort();
    this.startupAbort = undefined;
    this.stopLiveStream();
    const stoppedWatcher = this.pauseWatcher();
    return Promise.allSettled([this.startupDone, stoppedWatcher]).then(() => {});
  }

  private pauseWatcher(): Promise<void> {
    this.loopToken++;
    this.stream?.stop();
    this.stream = undefined;
    if (this.running) {
      this.running = false;
      this.onStateChange();
    }
    this.postRunning(false);
    this.postStatus('stopped', 'Stopped');
    return this.streamDone;
  }

  private async runManualAction(fn: () => Promise<void>): Promise<void> {
    if (!vscode.workspace.isTrusted) {
      this.postError('Trust this workspace before running Blackburn.');
      return;
    }
    if (this.disposed || this.actionBusy) return;
    this.actionBusy = true;
    try {
      await fn();
    } catch (err) {
      this.postError(err instanceof Error ? err.message : String(err));
    } finally {
      this.actionBusy = false;
    }
  }

  private async receive(message: unknown): Promise<void> {
    if (!message || typeof message !== 'object' || Array.isArray(message)) return;
    const m = message as Record<string, unknown>;
    switch (m.type) {
      case 'frameAck':
        if (this.pendingLiveFrame) {
          const pending = this.pendingLiveFrame;
          this.pendingLiveFrame = undefined;
          this.sendLiveFrame(pending.dataUrl, pending.width, pending.height);
        } else this.liveFrameInFlight = false;
        return;
      case 'touch': {
        if (!vscode.workspace.isTrusted || !['down', 'move', 'up'].includes(String(m.phase)) || typeof m.nx !== 'number' || typeof m.ny !== 'number' || !Number.isFinite(m.nx) || !Number.isFinite(m.ny)) return;
        const nx = Math.max(0, Math.min(1, m.nx));
        const ny = Math.max(0, Math.min(1, m.ny));
        this.liveStream?.write(`TOUCH ${m.phase} ${nx.toFixed(4)} ${ny.toFixed(4)}\n`);
        return;
      }
      case 'button-home':
        if (vscode.workspace.isTrusted) this.liveStream?.write('BUTTON home\n');
        return;
      case 'button-lock':
        if (vscode.workspace.isTrusted) this.liveStream?.write('BUTTON lock\n');
        return;
      case 'rotate-left':
        if (vscode.workspace.isTrusted) this.liveStream?.write('ROTATE left\n');
        return;
      case 'rotate-right':
        if (vscode.workspace.isTrusted) this.liveStream?.write('ROTATE right\n');
        return;
      case 'ready':
        this.postRunning(this.running);
        if (this.lastState.deviceName) this.post({ type: 'device', name: this.lastState.deviceName });
        if (this.lastState.dataUrl) {
          if (this.lastState.dataUrl.startsWith('data:image/jpeg;')) this.sendLiveFrame(this.lastState.dataUrl, this.lastState.liveSize?.width, this.lastState.liveSize?.height);
          else this.post({ type: 'frame', dataUrl: this.lastState.dataUrl, text: this.lastState.statusText, changed: this.lastState.changed ?? [], metaText: this.lastState.metaText });
        }
        if (this.lastState.dataUrl?.startsWith('data:image/jpeg;')) this.postMeta(this.lastState.metaText, this.lastState.changed ?? []);
        if (this.lastState.error) this.postError(this.lastState.error);
        else this.postStatus(this.lastState.statusState, this.lastState.statusText);
        return;
      case 'start':
        void this.startLoop();
        return;
      case 'stop':
        this.stopLoop();
        return;
      case 'rebuild': {
        let resumeToken: number | undefined;
        await this.runManualAction(async () => {
          const wasRunning = this.running;
          const stopped = this.pauseWatcher();
          const token = this.loopToken;
          if (wasRunning) resumeToken = token;
          // SIGINT is asynchronous; wait for watcher exit before touching DerivedData.
          await stopped;
          if (this.disposed || this.loopToken !== token) return;
          const { mode: activeMode } = await this.ensureSimulatorReady(token);
          if (this.disposed || this.loopToken !== token) return;
          this.postStatus('building', 'Rebuilding app…');
          await this.cli.run(['preview', '--dir=' + this.dir, ...(this.activeUdid ? ['--udid=' + this.activeUdid] : []), '--once', '--hot-reload=false', '--json', ...(this.liveStream ? [] : ['--shot-out=' + this.shotPath])], this.dir);
          if (this.disposed || this.loopToken !== token) return;
          if (this.liveStream) {
            this.postStatus('watching', 'Live (' + activeMode + ') · ' + new Date().toLocaleTimeString());
            this.liveStream.write('PING\n');
          } else await this.publishScreenshot('Live (' + activeMode + ') · ' + new Date().toLocaleTimeString(), [], undefined, token);
        });
        if (!this.disposed && resumeToken !== undefined && this.loopToken === resumeToken) void this.startLoop();
        return;
      }
      case 'snapshot':
        await this.runManualAction(async () => {
          const token = this.loopToken;
          const { mode: activeMode } = await this.ensureSimulatorReady(token);
          if (this.disposed || this.loopToken !== token) return;
          this.postStatus('building', 'Capturing simulator frame…');
          await this.cli.run(['sim', 'shot', this.shotPath], this.dir);
          await this.publishScreenshot('Snapshot (' + activeMode + ') · ' + new Date().toLocaleTimeString(), [], undefined, token);
        });
        return;
      case 'appearance': {
        const value = m.value === 'light' || m.value === 'dark' ? m.value : '';
        if (!value) return;
        await this.runManualAction(async () => {
          const token = this.loopToken;
          const { mode: activeMode } = await this.ensureSimulatorReady(token);
          if (this.disposed || this.loopToken !== token) return;
          this.postStatus('building', 'Switching appearance to ' + value + '…');
          await this.cli.run(['sim', 'ui', '--dir=' + this.dir, ...(this.activeUdid ? ['--udid=' + this.activeUdid] : []), '--json', '--appearance=' + value], this.dir);
          if (this.disposed || this.loopToken !== token) return;
          if (this.liveStream) {
            this.postStatus('watching', 'Live (' + activeMode + ' · ' + value + ') · ' + new Date().toLocaleTimeString());
            this.liveStream.write('PING\n');
          } else {
            await this.cli.run(['sim', 'shot', this.shotPath], this.dir);
            await this.publishScreenshot('Live (' + value + ') · ' + new Date().toLocaleTimeString(), [], undefined, token);
          }
        });
        return;
      }
      case 'launchWayland':
        await vscode.commands.executeCommand('blackburn.launchWaylandSimulator');
        return;
    }
  }

  private cleanup(): void {
    if (this.disposed) return;
    this.disposed = true;
    this.startupAbort?.abort();
    this.startupAbort = undefined;
    this.stopLiveStream();
    this.loopToken++;
    this.stream?.stop();
    this.stream = undefined;
    if (this.running) {
      this.running = false;
      this.onStateChange();
    }
    if (LivePreviewPanel.current === this) LivePreviewPanel.current = undefined;
    void fs.unlink(this.shotPath).catch(() => {});
    this.subscriptions.forEach(s => s.dispose());
  }

  dispose(): void {
    this.panel.dispose();
  }
}
