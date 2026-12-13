import { request } from "@playwright/test";
import { execFile, spawn } from "node:child_process";
import { createWriteStream } from "node:fs";
import { mkdir, mkdtemp, rm } from "node:fs/promises";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import path from "node:path";
import { promisify } from "node:util";
import { fileURLToPath } from "node:url";

const execFileAsync = promisify(execFile);
const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..", "..");
const password = "e2e-test-password";

async function freePort() {
  const server = createServer();
  await new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", resolve);
  });
  const address = server.address();
  const port = address.port;
  await new Promise((resolve, reject) => {
    server.close(error => error ? reject(error) : resolve());
  });
  return port;
}

async function stopServer(child) {
  if (!child || child.exitCode !== null || child.signalCode !== null) return;
  const exited = new Promise(resolve => child.once("exit", resolve));
  child.kill();
  let timer;
  await Promise.race([
    exited,
    new Promise(resolve => { timer = setTimeout(resolve, 10_000); }),
  ]);
  clearTimeout(timer);
  if (child.exitCode === null && child.signalCode === null) {
    child.kill("SIGKILL");
    await exited;
  }
}

async function waitUntilHealthy(baseURL, child) {
  const deadline = Date.now() + 30_000;
  let lastError = "服务尚未响应";
  let spawnError = null;
  child.once("error", error => { spawnError = error; });
  while (Date.now() < deadline) {
    if (spawnError) throw spawnError;
    if (child.exitCode !== null) throw new Error(`Go 服务提前退出，退出码 ${child.exitCode}`);
    try {
      const response = await fetch(baseURL + "/api/health", {
        signal: AbortSignal.timeout(1000),
      });
      if (response.ok) {
        const health = await response.json();
        if (health.ok) return;
      } else {
        lastError = `HTTP ${response.status}`;
      }
    } catch (error) {
      lastError = error.message;
    }
    await new Promise(resolve => setTimeout(resolve, 200));
  }
  throw new Error(`等待 Go 服务就绪超时：${lastError}`);
}

export default async function globalSetup() {
  const tempRoot = await mkdtemp(path.join(tmpdir(), "musiclibdoc-e2e-"));
  const dataDir = path.join(tempRoot, "data");
  const musicDir = path.join(tempRoot, "music");
  await mkdir(dataDir, { recursive: true });
  await mkdir(musicDir, { recursive: true });

  const artifactDir = path.join(root, ".playwright");
  const authDir = path.join(artifactDir, "auth");
  await mkdir(authDir, { recursive: true });
  const log = createWriteStream(path.join(artifactDir, "server.log"), { flags: "w" });
  const binary = path.join(tempRoot, process.platform === "win32" ? "musiclibdoc.exe" : "musiclibdoc");
  let child;
  let apiContext;
  try {
    await execFileAsync("go", ["build", "-o", binary, "./cmd/musiclibdoc"], {
      cwd: root,
      timeout: 120_000,
      windowsHide: true,
    });
    const port = await freePort();
    const baseURL = `http://127.0.0.1:${port}`;
    child = spawn(binary, [
      "--serve",
      "--bind", "127.0.0.1",
      "--port", String(port),
      "--data-dir", dataDir,
      "--set-music-dirs", musicDir,
      "--set-username", "admin",
      "--set-password-stdin",
    ], {
      cwd: tempRoot,
      env: { ...process.env, TRIM_PKGVAR: dataDir },
      stdio: ["pipe", "pipe", "pipe"],
      windowsHide: true,
    });
    child.stdout.pipe(log);
    child.stderr.pipe(log);
    child.stdin.end(password + "\n");

    await waitUntilHealthy(baseURL, child);
    apiContext = await request.newContext({ baseURL });
    const login = await apiContext.post("/api/login", {
      data: { username: "admin", password },
    });
    if (!login.ok()) {
      throw new Error(`保存测试会话前登录失败：HTTP ${login.status()} ${await login.text()}`);
    }
    await apiContext.storageState({ path: path.join(authDir, "admin.json") });
    process.env.E2E_BASE_URL = baseURL;
  } catch (error) {
    if (apiContext) await apiContext.dispose();
    await stopServer(child);
    await new Promise(resolve => log.end(resolve));
    await rm(tempRoot, { recursive: true, force: true });
    throw new Error(`前端冒烟服务初始化失败，日志见 .playwright/server.log：${error.message}`, { cause: error });
  }

  return async () => {
    await apiContext.dispose();
    await stopServer(child);
    await new Promise(resolve => log.end(resolve));
    await rm(tempRoot, { recursive: true, force: true });
  };
}
