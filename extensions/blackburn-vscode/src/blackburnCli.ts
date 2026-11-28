import { execFile, spawn } from 'node:child_process';
import type { ChildProcess } from 'node:child_process';

export type Section = 'general' | 'signing' | 'targets' | 'packages' | 'compliance' | 'device' | 'diagnostics' | 'organizer' | 'toolchain';
export interface Field { name: string; label: string; required?: boolean; options?: string[]; value?: string; placeholder?: string; type?: 'textarea' | 'checkbox'; }
export interface Action { section: Section; title: string; command: string[]; fields: Field[]; dir?: boolean; json?: boolean; fixed?: string[]; }
const field = (name: string, label = name, required = false, options?: string[], value?: string, placeholder?: string): Field => ({ name, label, required, options, value, placeholder });
const text = (name: string, label: string, required = false, value?: string, placeholder?: string): Field => ({ name, label, required, value, placeholder, type: 'textarea' });
const check = (name: string, label = name): Field => ({ name, label, type: 'checkbox' });
const action = (section: Section, title: string, command: string, fields: Field[] = [], dir = true, fixed: string[] = [], json = true): Action => ({ section, title, command: command.split(' '), fields, dir, fixed, json });
const bundle = (value?: string) => field('bundle-id', 'Bundle identifier', true, undefined, value, 'com.example.MyApp');
const scheme = (value?: string) => field('scheme', 'Scheme', false, undefined, value, 'MyApp');
const ipa = () => field('$path', 'IPA path', true, undefined, undefined, './MyApp.ipa');
// Flags and positional arguments are from internal/cli; do not accept raw command strings from the webview.
export const actions: Record<string, Action> = {
  projectInit: action('general', 'New iOS project (empty folder)', 'project init', [field('$name', 'Product name', true, undefined, 'MyApp', 'MyApp'), field('dir', 'Empty destination folder', true, undefined, undefined, '/path/to/MyApp'), field('template', 'Template', false, ['swiftui', 'uikit'], 'swiftui'), bundle('com.example.MyApp'), field('team', 'Team ID', false, undefined, undefined, 'ABCDE12345 (optional for Simulator)'), field('deployment-target', 'Minimum iOS', false, undefined, '17.0', '17.0')], false),
  projectInfo: action('general', 'Project information', 'project info'),
  projectEffective: action('general', 'Effective build settings', 'project info', [scheme(), field('configuration', 'Configuration', false, ['Debug', 'Release'], 'Debug'), field('sdk', 'SDK', false, ['iphonesimulator', 'iphoneos'], 'iphonesimulator')], true, ['--effective']),
  projectSet: action('general', 'Identity & build settings', 'project set', [field('bundle-id', 'Bundle identifier', false, undefined, undefined, 'com.example.MyApp'), field('display-name', 'Display name', false, undefined, undefined, 'MyApp'), field('version', 'Version', false, undefined, undefined, '1.0'), field('build-number', 'Build', false, undefined, undefined, '1'), field('team', 'Team ID', false, undefined, undefined, 'ABCDE12345'), field('deployment-target', 'Minimum iOS', false, undefined, undefined, '17.0'), field('signing-style', 'Signing', false, ['Automatic', 'Manual'], 'Automatic')]),
  projectGenerate: action('general', 'Generate Xcode project & sync back', 'project generate', [], true, ['--sync-back']),
  projectIcon: action('general', 'Install AppIcon (remove alpha)', 'project icon', [field('$path', 'PNG path', true, undefined, undefined, './AppIcon-1024.png')]),
  signingStatus: action('signing', 'Signing identities & keychain', 'signing status', [], false),
  keychainInit: action('signing', 'Initialize signing keychain', 'signing init-keychain', [field('keychain', 'Keychain name', false, undefined, 'blackburn-signing.keychain-db')], false),
  p12Import: action('signing', 'Import signing certificate', 'signing import-p12', [field('$path', 'P12 path', true, undefined, undefined, './distribution.p12'), field('keychain', 'Keychain name', false, undefined, 'blackburn-signing.keychain-db')], false),
  signingSync: action('signing', 'Sync provisioning profiles', 'signing sync', [bundle('com.example.MyApp'), field('method', 'Method', false, ['auto', 'match', 'sigh'], 'auto'), check('readonly', 'Read only')], false),
  capabilityList: action('signing', 'Enabled capabilities', 'project capability list'),
  capabilityCatalog: action('signing', 'Available capabilities', 'project capability catalog'),
  capabilityAdd: action('signing', 'Add capability', 'project capability add', [field('$id', 'Capability ID', true, undefined, undefined, 'push / app-groups / sign-in-with-apple'), field('value', 'Value', false, undefined, undefined, 'group.com.example.MyApp')]),
  capabilityRemove: action('signing', 'Remove capability', 'project capability remove', [field('$id', 'Capability ID', true, undefined, undefined, 'push'), field('value', 'Value')]),
  authStatus: action('signing', 'App Store Connect credentials', 'deploy auth status', [], false),
  authSet: action('signing', 'Save App Store Connect credentials', 'deploy auth set', [field('key-id', 'Key ID', true, undefined, undefined, 'AB12CD34EF'), field('issuer-id', 'Issuer ID', true, undefined, undefined, '00000000-0000-0000-0000-000000000000'), field('key-path', 'Private .p8 file path', true, undefined, undefined, '~/.appstoreconnect/AuthKey_XXXX.p8'), field('team-id', 'Team ID', false, undefined, undefined, 'ABCDE12345')], false),
  authVerify: action('signing', 'Verify App Store Connect access', 'deploy auth verify', [], false),
  targetAdd: action('targets', 'Add extension or test target', 'project target add', [field('kind', 'Kind', true, ['widget', 'notification-service', 'share', 'ui-test', 'framework'], 'widget'), field('name', 'Target name', true, undefined, 'MyAppWidget', 'MyAppWidget'), bundle('com.example.MyApp.widget'), field('app-group', 'App group', false, undefined, 'group.com.example.MyApp', 'group.com.example.MyApp')]),
  assetList: action('targets', 'Asset catalog', 'project asset list'),
  assetColor: action('targets', 'Add color asset', 'project asset color', [field('name', 'Name', true, undefined, 'BrandAccent', 'BrandAccent'), field('light', 'Light hex', true, undefined, '#0A84FF', '#0A84FF'), field('dark', 'Dark hex', false, undefined, '#409CFF', '#409CFF')]),
  assetImage: action('targets', 'Add image asset', 'project asset image', [field('name', 'Name', true, undefined, undefined, 'HeroImage'), field('1x', '1× image path'), field('2x', '2× image path'), field('3x', '3× image path'), check('preserve-vector', 'Preserve vector')]),
  l10nInit: action('targets', 'Create string catalog', 'project l10n init', [field('source-lang', 'Source language', false, undefined, 'en', 'en')]),
  l10nSet: action('targets', 'Set localized string', 'project l10n set', [field('key', 'Key', true, undefined, 'welcome.title', 'welcome.title'), field('locale', 'Locale', true, undefined, 'en', 'en'), field('value', 'Translation', true, undefined, 'Welcome', 'Welcome'), field('comment', 'Comment', false, undefined, 'Main greeting')]),
  l10nList: action('targets', 'Localized strings', 'project l10n list'),
  l10nAudit: action('targets', 'Audit translations', 'project l10n audit', [field('locales', 'Required locales (comma separated)', true, undefined, 'en,es,fr', 'en,es,fr')]),
  storekitInit: action('targets', 'Create StoreKit configuration', 'project storekit init', [field('name', 'Name', false, undefined, 'Products', 'Products'), text('products', 'Product JSON array or file', false, '[{"productID":"com.example.MyApp.pro","displayName":"Pro","description":"Unlock Pro features","type":"non-consumable","price":"4.99"}]')]),
  spmList: action('packages', 'Package dependencies', 'project spm list'),
  spmAdd: action('packages', 'Add Swift package', 'project spm add', [field('$name', 'Package name', true, undefined, undefined, 'Alamofire'), field('url', 'Git URL', true, undefined, undefined, 'https://github.com/Alamofire/Alamofire.git'), field('version', 'Version rule (from:1.0.0)', true, undefined, 'from:1.0.0', 'from:1.0.0'), field('product', 'Product', true, undefined, undefined, 'Alamofire')]),
  spmRemove: action('packages', 'Remove Swift package', 'project spm remove', [field('$name', 'Package name', true, undefined, undefined, 'Alamofire')]),
  complianceAudit: action('compliance', 'Audit privacy & submission readiness', 'project compliance audit'),
  privacyGenerate: action('compliance', 'Generate privacy manifest for review', 'project compliance generate-privacy'),
  simAppearance: action('device', 'Appearance', 'sim ui', [field('appearance', 'Appearance', true, ['light', 'dark'], 'dark')]),
  simType: action('device', 'Dynamic Type', 'sim ui', [field('content-size', 'Content size', true, ['extra-small', 'small', 'medium', 'large', 'extra-large', 'extra-extra-large', 'extra-extra-extra-large', 'accessibility-medium', 'accessibility-large', 'accessibility-extra-large', 'accessibility-extra-extra-large', 'accessibility-extra-extra-extra-large'], 'large')]),
  simClean: action('device', 'Clean 9:41 status bar', 'sim statusbar', [], true, ['--time=9:41', '--battery-state=charged', '--battery-level=100', '--wifi-mode=active', '--wifi-bars=3', '--cellular-mode=active', '--cellular-bars=4']),
  simClear: action('device', 'Clear status bar overrides', 'sim statusbar', [], true, ['--clear']),
  simPush: action('device', 'Send push notification', 'sim push', [bundle('com.example.MyApp'), text('payload', 'Push notification JSON', true, '{"aps":{"alert":{"title":"Hello","body":"Test push from Blackburn"},"badge":1,"sound":"default"}}')]),
  simLink: action('device', 'Open deep link', 'sim open', [field('url', 'URL', true, undefined, 'https://example.com', 'myapp://path or https://example.com')]),
  simPrivacy: action('device', 'Privacy permissions', 'sim privacy', [field('action', 'Action', true, ['grant', 'revoke', 'reset'], 'grant'), field('service', 'Service (camera, photos, all…)', true, undefined, 'photos', 'photos, camera, location, notifications, all'), bundle('com.example.MyApp')]),
  simLocation: action('device', 'Set GPS location', 'sim location', [field('lat', 'Latitude', true, undefined, '37.3349', '37.3349'), field('lon', 'Longitude', true, undefined, '-122.0090', '-122.0090')], true, ['--op=set']),
  simLocationClear: action('device', 'Clear GPS location', 'sim location', [], true, ['--op=clear']),
  simCopy: action('device', 'Copy to simulator clipboard', 'sim pbcopy', [text('text', 'Clipboard text', true, 'Hello from Linux')]),
  simPaste: action('device', 'Read simulator clipboard', 'sim pbpaste'),
  simShot: action('device', 'Capture screenshot', 'sim shot', [field('$path', 'Destination PNG path', true, undefined, '/tmp/simulator.png', '/tmp/simulator.png')], false, [], false),
  simSuite: action('device', 'Capture screenshot suite', 'sim screenshots', [bundle('com.example.MyApp'), field('devices', 'Device UDIDs (comma separated)', true, undefined, 'booted', 'booted'), text('screens', 'Screen names or JSON specs', true, '[{"name":"home-light","appearance":"light","content_size":"large"},{"name":"home-dark","appearance":"dark","content_size":"large"}]'), field('out', 'Output directory', false, undefined, 'screenshots', 'screenshots')]),
  crashList: action('diagnostics', 'Crash reports', 'crash list', [field('app', 'App filter', false, undefined, undefined, 'MyApp')]),
  crashSymbolicate: action('diagnostics', 'Symbolicate crash', 'crash symbolicate', [field('ips', 'IPS path (or remote:path)', true, undefined, undefined, 'remote:~/Library/Logs/DiagnosticReports/MyApp.ips'), field('dsym', 'Guest dSYM path', true, undefined, undefined, '~/Symbols/MyApp.app.dSYM')]),
  logs: action('diagnostics', 'Application logs', 'logs', [field('bundle-id', 'Bundle identifier', false, undefined, undefined, 'com.example.MyApp'), field('lines', 'Lines', false, undefined, '200', '200')], true, [], false),
  lsp: action('diagnostics', 'Write buildServer.json', 'lsp', [scheme()], true, ['--write-bsp']),
  debugLaunch: action('diagnostics', 'Launch waiting for debugger', 'debug', [bundle('com.example.MyApp')], true, ['--launch']),
  archive: action('organizer', 'Archive & export device IPA', 'deploy archive', [scheme(), field('output', 'Output directory', false, undefined, '.', '.'), field('method', 'Export method', false, ['app-store-connect', 'release-testing', 'debugging'], 'app-store-connect')]),
  validate: action('organizer', 'Validate IPA', 'deploy validate', [ipa(), check('offline', 'Offline validation')], false),
  upload: action('organizer', 'Upload IPA', 'deploy upload', [ipa(), field('track', 'Destination', false, ['testflight', 'appstore'], 'testflight'), field('app-id', 'App ID'), field('build-number', 'Build number', false, undefined, undefined, '1'), check('wait', 'Wait for processing'), text('release-notes', 'Release notes', false, undefined, 'Bug fixes and improvements')], false),
  release: action('organizer', 'Archive, validate & release', 'deploy release', [field('output', 'Output directory', false, undefined, '.', '.'), field('track', 'Destination', false, ['testflight', 'appstore'], 'testflight'), check('wait', 'Wait for processing'), check('bump-build', 'Increment build number'), text('release-notes', 'Release notes', false, undefined, 'Bug fixes and improvements')]),
  metadata: action('organizer', 'App Store version & localized metadata', 'deploy metadata', [field('app-id', 'App ID', true), field('version', 'Version', true, undefined, '1.0', '1.0'), field('release-type', 'Release type', false, ['AFTER_APPROVAL', 'MANUAL', 'SCHEDULED'], 'AFTER_APPROVAL'), field('build-id', 'Build ID'), field('locale', 'Locale', false, undefined, 'en-US', 'en-US'), text('whats-new', 'What’s new'), text('description', 'Description'), field('keywords', 'Keywords'), text('promo', 'Promotional text'), field('support-url', 'Support URL'), field('marketing-url', 'Marketing URL')], false),
  screenshots: action('organizer', 'Upload App Store screenshots', 'deploy screenshots', [field('localization-id', 'Localization ID', true), field('display-type', 'Display type', true, undefined, 'APP_IPHONE_67', 'APP_IPHONE_67'), field('files', 'PNG paths (comma separated)', true, undefined, undefined, './screenshots/home-light.png')], false),
  groupsList: action('organizer', 'TestFlight groups', 'deploy groups', [field('app-id', 'App ID', true)], false, ['--list']),
  groupsAdd: action('organizer', 'Attach TestFlight build', 'deploy groups', [field('group-id', 'Group ID', true), field('build-id', 'Build ID', true)], false, ['--add']),
  submit: action('organizer', 'Submit for App Review', 'deploy submit', [field('app-id', 'App ID', true), field('version-id', 'Version ID', true), check('@confirm', 'I reviewed this version and want to submit it to Apple')], false),
  toolchainStatus: action('toolchain', 'Host & guest tools / SDKs', 'toolchain status', [], false),
  toolchainSync: action('toolchain', 'Sync Apple tools', 'toolchain sync', [], false, ['--apple-tools']),
  toolchainRepair: action('toolchain', 'Repair toolchain', 'toolchain repair', [], false),
  kmpInfo: action('toolchain', 'Kotlin Multiplatform project', 'kmp info'),
  rnInfo: action('toolchain', 'React Native / Expo project', 'rn info'),
  devices: action('toolchain', 'Connected physical devices', 'device list'),
  ciInit: action('toolchain', 'Generate CI workflow', 'ci init', [field('framework', 'Framework', false, ['auto', 'native', 'flutter', 'react-native'], 'auto'), field('branch', 'Branch', false, undefined, 'main', 'main'), field('track', 'Track', false, ['testflight', 'appstore'], 'testflight')]),
  doctor: action('toolchain', 'Prerequisite diagnostics', 'doctor', [], false)
};
export type Values = Record<string, string | boolean>;
export function buildActionArgs(id: string, values: Values = {}, dir = '.'): string[] {
  const a = Object.hasOwn(actions, id) ? actions[id] : undefined;
  if (!a) throw new Error('Unknown Blackburn action');
  for (const key of Object.keys(values)) if (!a.fields.some(f => f.name === key)) throw new Error('Unknown field: ' + key);
  const args = [...a.command, ...(a.fixed ?? [])];
  if (a.dir) args.push('--dir=' + dir);
  if (a.json) args.push('--json');
  const positional: string[] = [];
  for (const f of a.fields) {
    const value = values[f.name] ?? f.value ?? '';
    if (typeof value !== 'string' && typeof value !== 'boolean') throw new Error('Invalid field type');
    if (f.required && (typeof value !== 'string' || !value.trim())) throw new Error(f.label + ' is required');
    if (f.type === 'checkbox' ? typeof value !== 'boolean' && value !== '' : typeof value !== 'string') throw new Error('Invalid field type: ' + f.name);
    if (typeof value === 'string' && (value.includes('\0') || value.length > 131072)) throw new Error('Invalid field value');
    if (f.options && value && !f.options.includes(String(value))) throw new Error('Invalid selection: ' + f.label);
    if (f.name === '@confirm') { if (value !== true) throw new Error('App Review confirmation is required'); continue; }
    if (value === '' || value === false) continue;
    if (f.name.startsWith('$')) { if (String(value).startsWith('-')) throw new Error('Positional value cannot start with -'); positional.push(String(value)); }
    else args.push('--' + f.name + '=' + String(value));
  }
  return [...args, ...positional];
}
function buildFamily(prefix: string, id: string, values: Values, dir: string): string[] {
  if (!actions[id] || actions[id].command[0] !== prefix) throw new Error('Invalid command family');
  return buildActionArgs(id, values, dir);
}
export const buildProjectArgs = (id: string, values: Values = {}, dir = '.') => buildFamily('project', id, values, dir);
export const buildSimEnvArgs = (id: string, values: Values = {}, dir = '.') => buildFamily('sim', id, values, dir);
export const buildDeployArgs = (id: string, values: Values = {}, dir = '.') => buildFamily('deploy', id, values, dir);
export const buildToolchainArgs = (id: string, values: Values = {}) => buildFamily('toolchain', id, values, '.');
export function parseJsonOutput(output: string): unknown { return JSON.parse(output.trim().replace(/^\uFEFF/, '')); }
export function redactSecrets(value: string, secrets: string[] = []): string {
  for (const secret of secrets) if (secret) value = value.split(secret).join('[REDACTED]');
  return value.replace(/-----BEGIN [^-]*PRIVATE KEY-----[\s\S]*?(?:-----END [^-]*PRIVATE KEY-----|$)/g, '[REDACTED PRIVATE KEY]')
    .replace(/((?:password|passwd|token|authorization|secret|private_key|key_path|key-path|key_id|issuer_id)["']?\s*[:=]\s*)("(?:[^"\\]|\\.)*"|'[^']*'|[^\s,;}]+)/gi, '$1"[REDACTED]"')
    .replace(/\bBearer\s+[A-Za-z0-9._~-]+/gi, 'Bearer [REDACTED]')
    .replace(/\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\b/g, '[REDACTED JWT]');
}
export interface Output { append(value: string): void; }
export interface BinaryStreamHandle { write(data: string): void; stop(): void; }
export interface StreamHandle { stop(): void; }
function collectSecrets(env: NodeJS.ProcessEnv): string[] {
  return Object.entries({ ...process.env, ...env }).filter(([k]) => /PASSWORD|TOKEN|SECRET|PRIVATE_KEY/.test(k)).map(([, v]) => v ?? '');
}
function createLineSplitter(onLine: (line: string) => void) {
  let pending = '', privateKey = false;
  return {
    push(chunk: string) {
      pending += chunk;
      let end: number;
      while ((end = pending.indexOf('\n')) >= 0) {
        const line = pending.slice(0, end + 1); pending = pending.slice(end + 1);
        if (/-----BEGIN .*PRIVATE KEY-----/.test(line)) privateKey = true;
        if (privateKey) { if (/-----END .*PRIVATE KEY-----/.test(line)) { privateKey = false; onLine('[REDACTED PRIVATE KEY]\n'); } }
        else onLine(line);
      }
    },
    flush() { if (pending && !privateKey) { onLine(pending); pending = ''; } }
  };
}
export class BlackburnCli {
  private children = new Set<ChildProcess>();
  private binary: () => string;
  private output: Output;
  private progress: (value: string) => void;
  constructor(binary: () => string, output: Output, progress: (value: string) => void = () => {}) {
    this.binary = binary; this.output = output; this.progress = progress;
  }
  async run(args: string[], cwd: string, env: NodeJS.ProcessEnv = {}, signal?: AbortSignal): Promise<string> {
    if (signal?.aborted) throw new Error('Operation cancelled');
    const secrets = collectSecrets(env);
    const emit = (s: string) => { const safe = redactSecrets(s, secrets); this.output.append(safe); this.progress(safe); };
    emit('› blackburn ' + redactSecrets(args.join(' ')) + '\n');
    return new Promise((resolve, reject) => {
      const splitter = createLineSplitter(emit);
      const child = execFile(this.binary(), args, { cwd, env: { ...process.env, ...env }, maxBuffer: 32 * 1024 * 1024, encoding: 'utf8' }, (error, stdout) => {
        signal?.removeEventListener('abort', abort);
        this.children.delete(child);
        splitter.flush();
        if (error) reject(new Error(redactSecrets(error.message, secrets)));
        else resolve(redactSecrets(stdout, secrets));
      });
      const abort = () => { child.kill('SIGTERM'); reject(new Error('Operation cancelled')); };
      signal?.addEventListener('abort', abort, { once: true });
      if (signal?.aborted) abort();
      this.children.add(child);
      child.stdout?.on('data', splitter.push); child.stderr?.on('data', splitter.push); child.stdin?.end();
    });
  }
  spawnStream(
    args: string[],
    cwd: string,
    onLine: (line: string) => void,
    onExit: (code: number | null, signal: NodeJS.Signals | null, err?: Error) => void,
    env: NodeJS.ProcessEnv = {}
  ): StreamHandle {
    const secrets = collectSecrets(env);
    this.output.append('› blackburn ' + redactSecrets(args.join(' '), secrets) + '\n');
    const child = spawn(this.binary(), args, { cwd, env: { ...process.env, ...env }, shell: false, stdio: ['ignore', 'pipe', 'pipe'] });
    this.children.add(child);
    let finished = false;
    const finish = (code: number | null, signal: NodeJS.Signals | null, err?: Error) => {
      if (finished) return;
      finished = true;
      this.children.delete(child);
      onExit(code, signal, err);
    };
    const stdoutSplitter = createLineSplitter(raw => {
      const line = redactSecrets(raw, secrets).trimEnd();
      if (!line) return;
      if (!line.trimStart().startsWith('{')) this.output.append(line + '\n');
      onLine(line);
    });
    const stderrSplitter = createLineSplitter(raw => {
      this.output.append(redactSecrets(raw, secrets));
    });
    child.stdout?.setEncoding('utf8');
    child.stderr?.setEncoding('utf8');
    child.stdout?.on('data', stdoutSplitter.push);
    child.stderr?.on('data', stderrSplitter.push);
    child.on('error', err => finish(null, null, new Error(redactSecrets(err.message, secrets))));
    child.on('close', (code, signal) => {
      stdoutSplitter.flush();
      stderrSplitter.flush();
      finish(code, signal);
    });
    return {
      stop: () => {
        this.children.delete(child);
        child.kill('SIGINT');
      }
    };
  }
  spawnBinary(
    args: string[],
    cwd: string,
    onChunk: (chunk: Buffer) => void,
    onExit: (code: number | null, signal: NodeJS.Signals | null, err?: Error) => void,
    env: NodeJS.ProcessEnv = {}
  ): BinaryStreamHandle {
    const secrets = collectSecrets(env);
    this.output.append('› blackburn ' + redactSecrets(args.join(' '), secrets) + '\n');
    const child = spawn(this.binary(), args, { cwd, env: { ...process.env, ...env }, shell: false, stdio: ['pipe', 'pipe', 'pipe'] });
    this.children.add(child);
    let finished = false;
    const stderr = createLineSplitter(line => this.output.append(redactSecrets(line, secrets)));
    const finish = (code: number | null, signal: NodeJS.Signals | null, err?: Error) => {
      if (finished) return;
      finished = true;
      stderr.flush();
      this.children.delete(child);
      onExit(code, signal, err);
    };
    child.stdout?.on('data', onChunk);
    child.stderr?.setEncoding('utf8');
    child.stderr?.on('data', stderr.push);
    // stdin can fail asynchronously when SSH exits between the writable check and write.
    child.stdin?.on('error', () => {});
    child.on('error', err => finish(null, null, new Error(redactSecrets(err.message, secrets))));
    child.on('close', (code, signal) => finish(code, signal));
    return {
      write: data => {
        if (!child.stdin?.writable || child.stdin.destroyed) return;
        try { child.stdin.write(data, () => {}); } catch { /* Stream closed during write. */ }
      },
      stop: () => {
        this.children.delete(child);
        try { child.stdin?.end(); } catch { /* Stream already closed. */ }
        child.kill('SIGINT');
      }
    };
  }
  dispose(): void { for (const child of this.children) child.kill(); this.children.clear(); }
}
