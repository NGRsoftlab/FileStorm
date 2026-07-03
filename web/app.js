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
  return {
    file_type: formData.get("file_type"),
    size_mb: Number(formData.get("size_mb")),
    duration_minutes: Number(formData.get("duration_minutes")),
    rate_per_minute: Number(formData.get("rate_per_minute")),
  };
}

function updateEstimate() {
  const payload = formPayload();
  const total = Math.max(0, payload.duration_minutes * payload.rate_per_minute);
  estimatedCount.textContent = `${total.toLocaleString("ru-RU")} файлов`;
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
    const row = document.createElement("div");
    row.className = "task";
    row.innerHTML = `
      <div class="task-title">
        <strong>${safeID}</strong>
        <span>${safeStatus} · ${task.size_mb} MB · ${task.duration_minutes} мин</span>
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

generationForm.addEventListener("input", updateEstimate);
generationForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  const submit = generationForm.querySelector("button[type='submit']");
  submit.disabled = true;

  try {
    const response = await request("/batch-generate", {
      method: "POST",
      body: JSON.stringify(formPayload()),
    });
    tasks.set(response.task_id, {
      id: response.task_id,
      status: "running",
      generated_files: 0,
      total_files: response.count,
      size_mb: Number(generationForm.elements.size_mb.value),
      duration_minutes: Number(generationForm.elements.duration_minutes.value),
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

updateEstimate();
loadStatus();
loadConfig();
loadFiles();
