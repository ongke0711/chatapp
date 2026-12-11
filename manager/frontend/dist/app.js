// Giao diện trình quản lý máy chủ: JavaScript thuần, gọi các method Go qua Wails.
import * as Go from './wailsjs/go/main/App.js';
import { EventsOn, ClipboardSetText } from './wailsjs/runtime/runtime.js';

const $ = (id) => document.getElementById(id);
let status = null;
let busy = false;

// ---------- tiện ích ----------

const errText = (e) => (typeof e === 'string' ? e : e?.message ?? String(e));

function log(level, text, time = new Date().toLocaleTimeString('vi-VN')) {
  const line = document.createElement('div');
  line.className = `line ${level}`;
  line.innerHTML = `<span class="t">${time}</span>`;
  line.append(document.createTextNode(text));
  $('console').append(line);
  $('console').scrollTop = $('console').scrollHeight;
}

function notice(text, kind = 'warn') {
  const n = $('notice');
  n.textContent = text;
  n.className = `notice ${kind}`;
  if (!text) n.classList.add('hidden');
}

/** Chạy thao tác dài: khoá nút, bắt lỗi (lỗi đã được Go ghi vào nhật ký thao tác). */
async function act(fn) {
  if (busy) return;
  busy = true;
  document.body.classList.add('busy');
  try {
    return await fn();
  } catch (e) {
    notice(errText(e), 'error');
  } finally {
    busy = false;
    document.body.classList.remove('busy');
    refresh();
  }
}

// ---------- tab ----------

function showTab(name) {
  document.querySelectorAll('.nav').forEach((b) => b.classList.toggle('active', b.dataset.tab === name));
  document.querySelectorAll('.tab').forEach((t) => t.classList.toggle('hidden', t.id !== `tab-${name}`));
  if (name === 'backup') loadLog();
}
document.querySelectorAll('.nav').forEach((b) => b.addEventListener('click', () => showTab(b.dataset.tab)));

// ---------- trạng thái ----------

async function refresh() {
  try {
    status = await Go.Status();
  } catch (e) {
    notice(errText(e), 'error');
    return;
  }
  render();
}

function render() {
  const s = status;
  if (!s) return;
  if (s.unsupportedOS) notice('Đang chạy thử ngoài Windows: chỉ xem giao diện, các thao tác không thực hiện.', 'info');

  $('side-foot').textContent = s.dir;
  const hero = $('hero');
  hero.className = `hero ${s.running ? 'on' : s.installed ? 'off' : 'none'}`;
  $('hero-title').textContent = s.running ? `Đang chạy` : s.installed ? 'Đang tắt' : 'Chưa cài đặt';
  $('hero-sub').textContent = s.running
    ? `Cổng ${s.port} · nhân viên đang kết nối được`
    : s.installed ? 'Nhân viên sẽ thấy "Mất kết nối" cho tới khi bật lại.'
    : 'Vào mục "Cài đặt / Cập nhật" để cài máy chủ.';
  $('btn-start').disabled = !s.installed || s.running;
  $('btn-stop').disabled = !s.installed || !s.running;
  $('btn-restart').disabled = !s.installed;

  const auto = $('autostart');
  auto.disabled = !s.installed;
  auto.checked = s.autostart;
  $('autostart-label').textContent = !s.installed ? 'Chưa cài đặt' : s.autostart ? 'Đang bật' : 'Đang tắt';

  const ul = $('addresses');
  ul.innerHTML = '';
  (s.addresses.length ? s.addresses : ['(không tìm thấy địa chỉ mạng)']).forEach((a) => {
    const li = document.createElement('li');
    li.innerHTML = `<code></code>`;
    li.firstChild.textContent = a;
    if (s.addresses.length) {
      const b = document.createElement('button');
      b.className = 'btn small ghost';
      b.textContent = 'Sao chép';
      b.onclick = () => ClipboardSetText(a).then(() => { b.textContent = 'Đã chép ✓'; setTimeout(() => (b.textContent = 'Sao chép'), 1500); });
      li.append(b);
    }
    ul.append(li);
  });

  $('fp-box').classList.toggle('hidden', !s.fingerprint);
  $('fingerprint').textContent = s.fingerprint || '';

  // cài đặt
  const canInstall = s.packageExe;
  $('install-form').classList.toggle('hidden', !canInstall);
  const un = $('install-unavailable');
  un.classList.toggle('hidden', canInstall);
  un.textContent = s.fromInstall
    ? 'Đây là bản trình quản lý đã cài trong C:\\ChatServer. Để cập nhật lên phiên bản mới: tải gói cài mới, giải nén, rồi chạy QuanLyMayChu.exe trong thư mục vừa giải nén.'
    : 'Không thấy chat-server.exe cạnh trình quản lý. Hãy giải nén toàn bộ gói cài rồi chạy QuanLyMayChu.exe trong thư mục đó.';
  const update = s.hasData;
  $('install-title').textContent = update ? 'Cập nhật máy chủ' : 'Cài đặt máy chủ';
  $('btn-install').textContent = update ? 'Cập nhật' : 'Cài đặt';
  $('install-mode').innerHTML = update
    ? 'Đã có dữ liệu trong <b>C:\\ChatServer\\data</b>: cập nhật chương trình, <b>giữ nguyên</b> tài khoản và tin nhắn.'
    : 'Cài mới vào <b>C:\\ChatServer</b>. Máy chủ sẽ tự chạy mỗi khi bật máy.';
  $('create-admin-row').classList.toggle('hidden', !update);
  if (!update) $('create-admin').checked = true;
  $('admin-fields').classList.toggle('hidden', !$('create-admin').checked);
  if (!$('port').dataset.touched) $('port').value = s.port;
  $('csv-row').classList.toggle('hidden', !s.csvRows);
  $('csv-label').textContent = `Tạo ${s.csvRows} tài khoản nhân viên từ nhan-vien.csv`;
  $('btn-uninstall').disabled = !s.installed && !s.hasData;
}

// Làm mới nhanh trạng thái chạy/tắt mỗi 3 giây; đầy đủ mỗi 20 giây.
setInterval(async () => {
  if (busy || !status) return;
  try {
    const running = await Go.Healthy();
    if (running !== status.running) refresh();
  } catch { /* bỏ qua */ }
}, 3000);
setInterval(() => { if (!busy) refresh(); }, 20000);

// ---------- hành động ----------

$('btn-start').onclick = () => act(() => Go.Start());
$('btn-stop').onclick = () => act(() => Go.Stop());
$('btn-restart').onclick = () => act(() => Go.Restart());
$('autostart').onchange = (e) => act(() => Go.SetAutostart(e.target.checked));
document.querySelectorAll('[data-open]').forEach((b) => (b.onclick = () => Go.Open(b.dataset.open).catch((e) => notice(errText(e), 'error'))));

$('port').oninput = () => ($('port').dataset.touched = '1');
$('create-admin').onchange = () => $('admin-fields').classList.toggle('hidden', !$('create-admin').checked);

$('install-form').onsubmit = (e) => {
  e.preventDefault();
  notice('');
  const createAdmin = $('create-admin').checked;
  const pass = $('admin-pass').value;
  if (createAdmin && pass !== $('admin-pass2').value) return notice('Hai lần nhập mật khẩu không khớp.', 'error');
  const opt = {
    port: Number($('port').value),
    createAdmin,
    adminUser: $('admin-user').value,
    adminName: $('admin-name').value,
    adminPass: pass,
    importCSV: $('import-csv').checked && !!status?.csvRows,
    noSleep: $('no-sleep').checked,
  };
  act(async () => {
    await Go.Install(opt);
    $('admin-pass').value = $('admin-pass2').value = '';
    notice('Cài đặt xong. Lối tắt "Máy chủ Chat" đã có trên Desktop.', 'ok');
    showTab('status');
  });
};

$('btn-backup').onclick = () => act(async () => {
  const path = await Go.Backup();
  if (path) notice(`Đã sao lưu: ${path}`, 'ok');
});

async function loadLog() {
  const pre = $('server-log');
  pre.textContent = await Go.ReadLog();
  pre.scrollTop = pre.scrollHeight;
}
$('btn-log-refresh').onclick = loadLog;

$('delete-data').onchange = () => $('confirm-row').classList.toggle('hidden', !$('delete-data').checked);
$('btn-uninstall').onclick = () => {
  const del = $('delete-data').checked;
  if (del && $('confirm-text').value.trim().toUpperCase() !== 'XOA') return notice('Gõ XOA để xác nhận xoá dữ liệu.', 'error');
  act(async () => {
    await Go.Uninstall(del);
    notice('Đã gỡ cài đặt.', 'ok');
  });
};

$('btn-clear').onclick = () => ($('console').innerHTML = '');

EventsOn('log', (l) => log(l.level, l.text, l.time));

refresh();
log('info', 'Sẵn sàng.');
