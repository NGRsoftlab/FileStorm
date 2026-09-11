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

function taskPercent(task) {
  if (!task.total_files) return 0;
  return Math.min(100, Math.round((task.generated_files / task.total_files) * 100));
}

function renderTasks() {
  if (tasks.size === 0) {
    tasksEl.className = "task-list empty";
    tasksEl.textContent = "Нет активных задач";
    return;
  }

  tasksEl.className = "task-list";
  tasksEl.innerHTML = "";

  for (const task of tasks.values()) {
    const percent = taskPercent(task);
    const safeID = escapeHTML(task.id);
    const safeStatus = escapeHTML(task.status);
    const archive = task.archive_depth ? ` · глубина ${task.archive_depth}` : "";
    const size = task.mode === "malicious"
      ? "исходный размер образца"
      : `${task.min_size_mb || task.size_mb}-${task.max_size_mb || task.size_mb} MB`;
    const details = task.mode === "mixed"
      ? `Смешанный поток · ${task.load_mode === "bursty" ? "Рваная" : "Равномерная"} · Образцы ${task.generated_samples || 0}/${task.planned_samples || 0}, синтетические ${task.generated_synthetic || 0}/${task.total_files - (task.planned_samples || 0)}`
      : `${task.mode || "uniform"} · ${size}${archive}`;
    const row = document.createElement("div");
    row.className = "task";
    row.innerHTML = `
      <div class="task-title">
        <strong>${safeID}</strong>
        <span>${safeStatus} · ${escapeHTML(details)} · ${task.duration_minutes} мин${task.failed_files ? ` · Ошибок: ${task.failed_files}` : ""}</span>
      </div>
      <div>
        <div class="progress"><div style="width:${percent}%"></div></div>
        <div class="file-meta">${task.generated_files} из ${task.total_files} · ${percent}%</div>
      </div>
    `;

    const cancel = document.createElement("button");
    cancel.type = "button";
    cancel.textContent = "Отменить";
    cancel.disabled = task.status !== "running";
    cancel.addEventListener("click", () => cancelTask(task.id));
    row.append(cancel);
    tasksEl.append(row);
  }
}

async function pollTask(taskID) {
  try {
    const task = await request(`/batch-generate/${taskID}/status`);
    tasks.set(taskID, task);
    renderTasks();

    if (task.status === "running") {
      window.setTimeout(() => pollTask(taskID), 1500);
      return;
    }

    await loadFiles();
  } catch (error) {
    showToast(error.message);
  }
}

async function cancelTask(taskID) {
  try {
    await request(`/batch-generate/${taskID}/cancel`, { method: "POST" });
    await pollTask(taskID);
    showToast("Задача отменена");
  } catch (error) {
    showToast(error.message);
  }
}

async function loadStatus() {
  try {
    await request("/status");
    serverStatus.textContent = "Сервер работает";
    serverStatus.className = "status-pill ok";
  } catch {
    serverStatus.textContent = "Сервер недоступен";
    serverStatus.className = "status-pill fail";
  }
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
    remove.className = "danger";
    remove.textContent = "Удалить";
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
});
generationForm.addEventListener("change", () => {
  updateModePanels();
  updateEstimate();
});
generationForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  const submit = generationForm.querySelector("button[type='submit']");
  submit.disabled = true;

  try {
    const payload = formPayload();
    validatePayload(payload);
    const response = await request("/batch-generate", {
      method: "POST",
      body: JSON.stringify(payload),
    });
    tasks.set(response.task_id, {
      id: response.task_id,
      status: "running",
      generated_files: 0,
      total_files: response.count,
      size_mb: payload.size_mb,
      min_size_mb: payload.min_size_mb || payload.size_mb,
      max_size_mb: payload.max_size_mb || payload.size_mb,
      duration_minutes: payload.duration_minutes,
      mode: payload.mode,
      malicious_types: payload.malicious_types,
      load_mode: payload.load_mode,
      sample_percent: payload.sample_percent,
      planned_samples: payload.mode === "mixed" ? Math.round(response.count * payload.sample_percent / 100) : 0,
      archive_depth: payload.archive_depth,
    });
    renderTasks();
    pollTask(response.task_id);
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

document.querySelector("#refreshTasks").addEventListener("click", () => {
  for (const taskID of tasks.keys()) {
    pollTask(taskID);
  }
});
document.querySelector("#refreshFiles").addEventListener("click", loadFiles);

updateModePanels();
updateEstimate();
loadStatus();
loadConfig();
loadFiles();
