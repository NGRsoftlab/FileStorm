const api = "/api/v1";
const tasks = new Map();

const generationForm = document.querySelector("#generationForm");
const pathForm = document.querySelector("#pathForm");
const outputPath = document.querySelector("#outputPath");
const tasksEl = document.querySelector("#tasks");
const filesBody = document.querySelector("#filesBody");
const estimatedCount = document.querySelector("#estimatedCount");
const serverStatus = document.querySelector("#serverStatus");
const toast = document.querySelector("#toast");
const modePanels = document.querySelectorAll("[data-mode-panel]");
const generationSummary = document.querySelector("#generationSummary");
const modeTabs = document.querySelectorAll(".mode-tab");
const archiveSettings = document.querySelector("#archiveSettings");
const archivePasswordRow = document.querySelector("#archivePasswordRow");
const archiveStaticPasswordRow = document.querySelector("#archiveStaticPasswordRow");
const archiveDynamicPasswordHint = document.querySelector("#archiveDynamicPasswordHint");

function showToast(message) {
  toast.textContent = message;
  toast.hidden = false;
  window.clearTimeout(showToast.timer);
  showToast.timer = window.setTimeout(() => {
    toast.hidden = true;
  }, 3200);
}

function escapeHTML(value) {
  return String(value).replace(/[&<>"']/g, (char) => ({
    "&": "&amp;",
    "<": "&lt;",
    ">": "&gt;",
    '"': "&quot;",
    "'": "&#39;",
  })[char]);
}

async function request(path, options = {}) {
  const response = await fetch(`${api}${path}`, {
    cache: "no-store",
    signal: AbortSignal.timeout(10000),
    headers: { "Content-Type": "application/json", ...(options.headers || {}) },
    ...options,
  });

  if (!response.ok) {
    const text = await response.text();
    throw new Error(text || `HTTP ${response.status}`);
  }

  const contentType = response.headers.get("content-type") || "";
  if (contentType.includes("application/json")) {
    return response.json();
  }
  return response.text();
}

function formPayload() {
  const formData = new FormData(generationForm);
  const mode = formData.get("mode") || "uniform";
  const payload = {
    mode,
    duration_minutes: Number(formData.get("duration_minutes")),
    rate_per_minute: Number(formData.get("rate_per_minute")),
  };

  if (mode === "mixed") {
    payload.sample_percent = Number(formData.get("sample_percent"));
    payload.load_mode = formData.get("load_mode") || "uniform";
    payload.size_mode = formData.get("size_mode") || "fixed";
    payload.file_types = payload.sample_percent < 100 ? formData.getAll("file_types") : [];
    payload.malicious_types = payload.sample_percent > 0 ? formData.getAll("malicious_types") : [];
    if (payload.sample_percent < 100) {
      if (payload.size_mode === "range") {
        payload.min_size_mb = Number(formData.get("min_size_mb"));
        payload.max_size_mb = Number(formData.get("max_size_mb"));
      } else { payload.size_mb = Number(formData.get("size_mb")); }
    }
    appendArchiveOptions(payload, formData);
    return payload;
  }

  if (mode === "malicious") {
    payload.malicious_types = Array.from(
      generationForm.querySelectorAll('input[name="malicious_types"]:checked'),
      (input) => input.value,
    );
    return payload;
  }

  if (mode === "bursty") {
    payload.file_types = formData.getAll("file_types");
    payload.min_size_mb = Number(formData.get("min_size_mb"));
    payload.max_size_mb = Number(formData.get("max_size_mb"));
    payload.size_mb = payload.max_size_mb;
    appendArchiveOptions(payload, formData);
    return payload;
  }

  payload.file_type = formData.get("file_type");
  payload.size_mb = Number(formData.get("size_mb"));
  appendArchiveOptions(payload, formData);
  return payload;
}

function appendArchiveOptions(payload, formData) {
  if (!payloadHasArchive(payload)) {
    return;
  }

  payload.archive_depth = Number(formData.get("archive_depth"));
  if (payloadHasPasswordArchive(payload)) {
    payload.archive_password_mode = String(formData.get("archive_password_mode") || "static");
    if (payload.archive_password_mode === "static") {
      payload.archive_password = String(formData.get("archive_password") || "");
    }
  }
}

function currentMode() {
  return new FormData(generationForm).get("mode") || "uniform";
}

function updateModePanels() {
  const mode = currentMode();
  const percent = Number(generationForm.elements.sample_percent.value);
  const sizeMode = generationForm.elements.size_mode.value;
  generationForm.classList.toggle("mode-uniform", mode === "uniform");
  generationForm.classList.toggle("mode-bursty", mode === "bursty");

  for (const panel of modePanels) {
    panel.hidden = !panel.dataset.modePanel.split(" ").includes(mode);
    if (mode === "mixed") {
      if (panel.dataset.mixedSource === "synthetic" && percent === 100) panel.hidden = true;
      if (panel.dataset.mixedSource === "samples" && percent === 0) panel.hidden = true;
      if (panel.dataset.sizeMode && panel.dataset.sizeMode !== sizeMode) panel.hidden = true;
    }
    for (const input of panel.querySelectorAll("input, select")) {
      input.disabled = panel.hidden;
    }
  }
  for (const tab of modeTabs) {
    const input = tab.querySelector("input");
    tab.classList.toggle("active", input.checked);
  }
  document.querySelector("#rateLabel").textContent = mode === "bursty" ||
    (mode === "mixed" && generationForm.elements.load_mode.value === "bursty")
    ? "Файлов в минуту, в среднем" : "Файлов в минуту";
  updateArchiveSettings();
}

function payloadFileTypes(payload) {
  if (payload.mode === "malicious") return payload.malicious_types;
  return payload.mode === "bursty" || payload.mode === "mixed" ? payload.file_types : [payload.file_type];
}

function payloadHasArchive(payload) {
  if (payload.mode === "malicious") return false;
  return payloadFileTypes(payload).some((fileType) => fileType === "zip" || fileType === "zip_password");
}

function payloadHasPasswordArchive(payload) {
  if (payload.mode === "malicious") return false;
  return payloadFileTypes(payload).includes("zip_password");
}

function updateArchiveSettings() {
  const payload = formPayload();
  const hasArchive = payloadHasArchive(payload);
  const hasPasswordArchive = payloadHasPasswordArchive(payload);
  const passwordMode = payload.archive_password_mode || "static";

  archiveSettings.hidden = !hasArchive;
  archivePasswordRow.hidden = !hasPasswordArchive;
  archiveStaticPasswordRow.hidden = !hasPasswordArchive || passwordMode !== "static";
  archiveDynamicPasswordHint.hidden = !hasPasswordArchive || passwordMode !== "dynamic";
}

function updateEstimate() {
  const payload = formPayload();
  const total = Math.max(0, payload.duration_minutes * payload.rate_per_minute);
  const formattedTotal = total.toLocaleString("ru-RU");
  if (payload.mode === "mixed") {
    const samples = Math.round(total * payload.sample_percent / 100);
    const size = payload.size_mode === "range" ? `${payload.min_size_mb}-${payload.max_size_mb} MB` : `${payload.size_mb} MB`;
    const synthetic = payload.sample_percent < 100
      ? `Синтетические: ${payload.file_types.join(", ") || "не выбраны"} · ${size}` : "";
    const sample = payload.sample_percent > 0
      ? `Образцы: ${payload.malicious_types.join(", ") || "не выбраны"} · исходный размер` : "";
    estimatedCount.textContent = `${formattedTotal} файлов`;
    generationSummary.innerHTML = `<strong>${formattedTotal} файлов</strong>
      <span>${total - samples} синтетических · ${samples} образцов</span>
      <span>${escapeHTML([synthetic, sample].filter(Boolean).join("; "))}</span>
      <span>${payload.load_mode === "bursty" ? "Рваная" : "Равномерная"} нагрузка</span>`;
    return;
  }
  const modeLabel = payload.mode === "bursty" ? "Рваная" : payload.mode === "malicious" ? "Malicious" : "Равномерная";
  estimatedCount.textContent = `${formattedTotal} файлов`;

  const types = payload.mode === "malicious"
    ? (payload.malicious_types.length > 0 ? payload.malicious_types.join(", ") : "формат не выбран")
    : payload.mode === "bursty"
      ? (payload.file_types.length > 0 ? payload.file_types.join(", ") : "тип не выбран")
      : payload.file_type;
  const size = payload.mode === "malicious"
    ? "исходный размер образца"
    : payload.mode === "bursty"
    ? `${payload.min_size_mb}-${payload.max_size_mb} MB`
    : `${payload.size_mb} MB`;
  const archive = payloadHasArchive(payload)
    ? ` · глубина ${payload.archive_depth || 1}`
    : "";
  const password = payloadHasPasswordArchive(payload)
    ? ` · пароль ${payload.archive_password_mode === "dynamic" ? "из списка" : "статичный"}`
    : "";

  generationSummary.innerHTML = `
    <strong>${formattedTotal} файлов</strong>
    <span>${modeLabel} · ${escapeHTML(types)} · ${escapeHTML(size)}${archive}${password}</span>
  `;
}

function validatePayload(payload) {
  if (payload.mode === "mixed") {
    if (!Number.isInteger(payload.sample_percent) || payload.sample_percent < 0 || payload.sample_percent > 100) {
      throw new Error("Доля образцов должна быть целым числом от 0 до 100");
    }
    if (payload.sample_percent > 0 && payload.malicious_types.length === 0) throw new Error("Выберите форматы образцов");
    if (payload.sample_percent < 100) {
      if (payload.file_types.length === 0) throw new Error("Выберите синтетические форматы");
      if (payload.size_mode === "range" && (!(payload.min_size_mb > 0) || !(payload.max_size_mb >= payload.min_size_mb))) {
        throw new Error("Проверьте диапазон размеров синтетических файлов");
      }
      if (payload.size_mode === "fixed" && !(payload.size_mb > 0)) throw new Error("Укажите размер синтетических файлов");
    }
  }
  if (payload.mode === "malicious") {
    if (!payload.malicious_types || payload.malicious_types.length === 0) {
      throw new Error("Выберите хотя бы один формат образца");
    }
    return;
  }

  if (payload.mode === "bursty") {
    if (!payload.file_types || payload.file_types.length === 0) {
      throw new Error("Выберите хотя бы один тип файла");
    }
    if (payload.min_size_mb <= 0 || payload.max_size_mb <= 0 || payload.min_size_mb > payload.max_size_mb) {
      throw new Error("Проверьте диапазон размеров");
    }
  }
  if (payloadHasArchive(payload) && (payload.archive_depth < 1 || payload.archive_depth > 5)) {
    throw new Error("Глубина архива должна быть от 1 до 5");
  }
  if (payloadHasPasswordArchive(payload) && payload.archive_password_mode === "static" && !payload.archive_password) {
    throw new Error("Введите пароль для запароленного архива");
  }
}

const activeTask = (task) => ["running", "cancelling"].includes(task.status);
const modeLabels = {uniform:"Равномерная", bursty:"Рваная", malicious:"Malicious", mixed:"Смешанный поток"};
const statusLabels = {running:"В работе", cancelling:"Останавливается", completed:"Завершена", cancelled:"Отменена", failed:"Ошибка"};
const expandedTasks = new Set();
const cancellingTasks = new Set();
const number = (value) => Number(value || 0).toLocaleString("ru-RU", {maximumFractionDigits:1});
const sizeNumber = (value) => Number(value || 0).toLocaleString("ru-RU", {maximumFractionDigits:3});
const duration = (seconds) => {
  const value = Math.max(0, Math.floor(seconds));
  return `${Math.floor(value / 60)}:${String(value % 60).padStart(2, "0")}`;
};

function renderTasks() {
  const filter = document.querySelector("#taskFilter").value;
  const visible = [...tasks.values()].filter(task => filter === "all" || (filter === "active" ? activeTask(task) : !activeTask(task)));
  document.querySelector("#taskCount").textContent = `${tasks.size} · активных ${[...tasks.values()].filter(activeTask).length}`;
  const focusedTask = document.activeElement?.closest("[data-task-id]")?.dataset.taskId;
  const focusedKind = document.activeElement?.tagName;
  tasksEl.replaceChildren();
  tasksEl.className = visible.length ? "task-list" : "task-list empty";
  if (!visible.length) { tasksEl.textContent = tasks.size ? "Нет задач по этому фильтру" : "Пока нет задач"; return; }
  for (const task of visible) {
    const success = task.generated_files || 0;
    const failed = task.failed_files || 0;
    const processed = success + failed;
    const total = task.total_files || 1;
    const percent = Math.min(100, Math.round(processed / total * 100));
    const elapsed = Math.max(0, ((task.finished_at ? Date.parse(task.finished_at) : Date.now()) - Date.parse(task.start_time)) / 1000);
    const rate = elapsed > 0 ? success * 60 / elapsed : 0;
    const formats = Object.entries(task.format_counts || {}).map(([type,count]) => `${type}: ${number(count)}`).join(" · ") || "Пока нет файлов";
    const row = document.createElement("article");
    row.className = "task";
    row.dataset.taskId = task.id;
    row.innerHTML = `
      <div class="task-head"><strong>${escapeHTML(modeLabels[task.mode] || task.mode)}</strong><span class="badge ${escapeHTML(task.status)}">${escapeHTML(statusLabels[task.status] || task.status)}</span></div>
      <div class="task-count"><span>Обработано ${number(processed)} / ${number(task.total_files)}</span><strong>${percent}%</strong></div>
      <div class="progress" role="progressbar" aria-label="Обработанные файлы" aria-valuemin="0" aria-valuemax="100" aria-valuenow="${percent}"><div class="success" style="width:${Math.min(100,success/total*100)}%"></div><div class="failure" style="width:${Math.min(100,failed/total*100)}%"></div></div>
      <dl class="metrics">
        <div><dt>Создано</dt><dd>${number(success)}</dd></div>
        <div><dt>Ошибок</dt><dd>${number(failed)}</dd></div>
        <div><dt>Время работы</dt><dd>${duration(elapsed)}</dd></div>
        <div><dt>Средняя, файлов/мин</dt><dd>${number(rate)}</dd></div>
        <div><dt>Задано, файлов/мин</dt><dd>${number(task.rate_per_minute)}</dd></div>
        <div><dt>Осталось попыток</dt><dd>${number(Math.max(0,total-processed))}</dd></div>
      </dl>
      ${task.last_error ? `<p class="task-error">${escapeHTML(task.last_error)}</p>` : ""}
      <div class="task-footer"><details ${expandedTasks.has(task.id) ? "open" : ""}><summary>Подробности</summary>
      <div class="task-details">
        <span class="task-id">${escapeHTML(task.id)}</span>
        <span>Начало: ${escapeHTML(new Date(task.start_time).toLocaleString("ru-RU"))}</span>
        ${task.finished_at ? `<span>Окончание: ${escapeHTML(new Date(task.finished_at).toLocaleString("ru-RU"))}</span>` : ""}
        <span>Длительность по плану: ${number(task.duration_minutes)} мин · Подача: ${task.load_mode === "bursty" ? "рваная" : "равномерная"}</span>
        <span>Синтетические: ${number(task.generated_synthetic)} / ${number(total-(task.planned_samples || 0))} · Образцы: ${number(task.generated_samples)} / ${number(task.planned_samples)}</span>
        <span>Выбрано: ${escapeHTML([...(task.file_types || []), ...(task.malicious_types || [])].filter((v,i,a)=>a.indexOf(v)===i).join(", "))}</span>
        <span>Размер синтетических: ${task.mode === "malicious" || task.sample_percent === 100 ? "—" : `${sizeNumber(task.min_size_mb || task.size_mb)}–${sizeNumber(task.max_size_mb || task.size_mb)} MB`}</span>
        <span>Создано по форматам: ${escapeHTML(formats)}</span>
        <span>Передано на запись: ${number(task.scheduled_files)}</span>
        ${task.archive_depth ? `<span>Глубина архивов: ${number(task.archive_depth)}</span>` : ""}
      </div></details></div>`;
    const details = row.querySelector("details");
    details.addEventListener("toggle", () => {
      if (!details.isConnected) return;
      if (details.open) expandedTasks.add(task.id); else expandedTasks.delete(task.id);
    });
    if (activeTask(task)) {
      const cancel = document.createElement("button");
      cancel.type = "button";
      cancel.className = "danger";
      cancel.textContent = task.status === "cancelling" ? "Останавливается" : "Остановить";
      cancel.disabled = task.status !== "running" || cancellingTasks.has(task.id);
      cancel.addEventListener("click", () => cancelTask(task.id));
      row.querySelector(".task-footer").append(cancel);
    }
    tasksEl.append(row);
    if (focusedTask === task.id) {
      const focus = focusedKind === "BUTTON" ? row.querySelector("button") : row.querySelector("summary");
      focus?.focus({preventScroll:true});
    }
  }
}

let monitorTimer;
let monitorRequest;
let lastFileRefresh = 0;
let filesDirty = false;
function refreshTasks() {
  if (monitorRequest) return monitorRequest;
  clearTimeout(monitorTimer);
  monitorRequest = (async () => {
    const sync = document.querySelector("#taskSync");
    try {
      const list = await request("/tasks");
      const changed = list.some(task => tasks.get(task.id)?.generated_files !== task.generated_files || tasks.get(task.id)?.status !== task.status);
      tasks.clear();
      for (const task of list) tasks.set(task.id, task);
      renderTasks();
      sync.textContent = "Обновлено " + new Date().toLocaleTimeString("ru-RU");
      sync.className = "";
      serverStatus.textContent = "Сервер доступен";
      serverStatus.className = "status-pill ok";
      filesDirty ||= changed;
      if (filesDirty && Date.now() - lastFileRefresh > 5000) {
        lastFileRefresh = Date.now();
        filesDirty = false;
        void loadFiles();
      }
    } catch {
      sync.textContent = "Нет связи · повтор через 2 с";
      sync.className = "stale";
      serverStatus.textContent = "Нет связи";
      serverStatus.className = "status-pill fail";
    } finally {
      monitorRequest = null;
      monitorTimer = window.setTimeout(refreshTasks, 2000);
    }
  })();
  return monitorRequest;
}

async function cancelTask(taskID) {
  cancellingTasks.add(taskID);
  renderTasks();
  try {
    await request(`/batch-generate/${encodeURIComponent(taskID)}/cancel`, {method:"POST"});
    if (monitorRequest) await monitorRequest;
    await refreshTasks();
    showToast("Остановка запрошена");
  } catch (error) { showToast(error.message); }
  finally { cancellingTasks.delete(taskID); renderTasks(); }
}

async function loadVersion() {
  const el = document.querySelector("#buildVersion");
  try {
    const info = await request("/version");
    const commit = info.commit === "unknown" ? "коммит не указан" : info.commit.slice(0,8);
    el.textContent = `${info.version} · ${commit}${info.modified ? " · изменено" : ""}`;
    el.title = `Версия: ${info.version}\nКоммит: ${info.commit}\nСобрано: ${info.built_at}`;
  } catch { el.textContent = "Версия недоступна"; }
}

const draftKey = "file-generator:draft:v1";
function saveDraft() {
  const values = {};
  for (const field of generationForm.elements) {
    if (!field.name || field.name === "archive_password") continue;
    if (field.type === "checkbox") {
      values[field.name] ??= [];
      if (field.checked) values[field.name].push(field.value);
    } else if (field.type !== "radio" || field.checked) values[field.name] = field.value;
  }
  try { localStorage.setItem(draftKey, JSON.stringify(values)); } catch { /* Storage may be unavailable. */ }
}
function restoreDraft() {
  try {
    const values = JSON.parse(localStorage.getItem(draftKey) || "{}");
    if (!values || typeof values !== "object") return;
    for (const field of generationForm.elements) {
      if (!field.name || field.name === "archive_password" || !(field.name in values)) continue;
      const value = values[field.name];
      if (field.type === "checkbox" && Array.isArray(value)) field.checked = value.includes(field.value);
      else if (field.type === "radio") field.checked = field.value === value;
      else if (typeof value === "string") field.value = value;
    }
    if (!generationForm.querySelector('input[name="mode"]:checked')) generationForm.elements.mode.value = "uniform";
  } catch { /* Ignore invalid or inaccessible saved state. */ }
}

async function loadConfig() {
  try {
    const config = await request("/file-config/output-path");
    outputPath.value = config.output_path;
  } catch (error) {
    showToast(error.message);
  }
}

function renderFiles(files) {
  if (!files || files.length === 0) {
    filesBody.innerHTML = `<tr><td colspan="4">Нет файлов</td></tr>`;
    return;
  }

  filesBody.innerHTML = "";
  for (const file of files) {
    const row = document.createElement("tr");
    const created = new Date(file.created_at).toLocaleString("ru-RU");
    const safeFilename = escapeHTML(file.filename);
    const safePath = escapeHTML(file.path);
    row.innerHTML = `
      <td>${safeFilename}<div class="file-meta">${safePath}</div></td>
      <td>${file.size_mb} MB</td>
      <td>${created}</td>
      <td></td>
    `;

    const remove = document.createElement("button");
    remove.type = "button";
    remove.className = "danger icon-button";
    remove.title = "Удалить файл";
    remove.setAttribute("aria-label", `Удалить ${file.filename}`);
    remove.innerHTML = '<img src="/icons/trash-2.svg" alt="">';
    remove.addEventListener("click", () => deleteFile(file.filename));
    row.lastElementChild.append(remove);
    filesBody.append(row);
  }
}

async function loadFiles() {
  try {
    const files = await request("/files");
    renderFiles(files);
  } catch (error) {
    showToast(error.message);
  }
}

async function deleteFile(filename) {
  try {
    await request(`/files/${encodeURIComponent(filename)}`, { method: "DELETE" });
    await loadFiles();
    showToast("Файл удалён");
  } catch (error) {
    showToast(error.message);
  }
}

generationForm.addEventListener("input", () => {
  updateModePanels();
  updateEstimate();
  saveDraft();
});
generationForm.addEventListener("change", () => {
  updateModePanels();
  updateEstimate();
  saveDraft();
});
generationForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  const submit = generationForm.querySelector("button[type='submit']");
  submit.disabled = true;

  try {
    const payload = formPayload();
    validatePayload(payload);
    await request("/batch-generate", {
      method: "POST",
      body: JSON.stringify(payload),
    });
    if (monitorRequest) await monitorRequest;
    await refreshTasks();
    showToast("Задача запущена");
  } catch (error) {
    showToast(error.message);
  } finally {
    submit.disabled = false;
  }
});

pathForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  try {
    await request("/file-config/output-path", {
      method: "PUT",
      body: JSON.stringify({ path: outputPath.value.trim() }),
    });
    await loadConfig();
    await loadFiles();
    showToast("Папка сохранена");
  } catch (error) {
    showToast(error.message);
  }
});

document.querySelector("#refreshTasks").addEventListener("click", refreshTasks);
document.querySelector("#taskFilter").addEventListener("change", renderTasks);
document.addEventListener("visibilitychange", () => { if (!document.hidden) refreshTasks(); });
document.querySelector("#refreshFiles").addEventListener("click", loadFiles);

restoreDraft();
updateModePanels();
updateEstimate();
loadVersion();
refreshTasks();
loadConfig();
loadFiles();
