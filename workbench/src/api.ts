const prefix = "/api/v1/workspace";

export let token = sessionStorage.getItem("eka.ragflow.access") || "";

export function setToken(value: string) {
  token = value;
  if (value) sessionStorage.setItem("eka.ragflow.access", value);
  else sessionStorage.removeItem("eka.ragflow.access");
}

async function request(path: string, init: RequestInit = {}) {
  const headers = new Headers(init.headers);
  if (token) headers.set("Authorization", `Bearer ${token}`);
  if (typeof init.body === "string") headers.set("Content-Type", "application/json");
  const response = await fetch(prefix + path, { ...init, headers });
  if (!response.ok) {
    const error = await response.json().catch(() => ({}));
    throw new Error(error.message || `请求失败（${response.status}）`);
  }
  return response;
}

export async function api<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await request(path, init);
  return response.status === 204 ? (undefined as T) : response.json();
}

export function json(method: string, value?: unknown): RequestInit {
  return { method, body: value === undefined ? undefined : JSON.stringify(value) };
}

export async function download(path: string, filename: string) {
  const response = await request(path);
  const url = URL.createObjectURL(await response.blob());
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = filename;
  anchor.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export async function pdfPreview(path: string) {
  const response = await request(path);
  const bytes = await response.arrayBuffer();
  return URL.createObjectURL(new Blob([bytes], { type: "application/pdf" }));
}

export async function stream(
  path: string,
  body: unknown,
  signal: AbortSignal,
  handle: (name: string, data: any) => void,
) {
  const response = await request(path, { ...json("POST", body), signal });
  if (!response.body) throw new Error("服务器未返回流式数据");
  const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
  let buffer = "";
  let ended = false;
  try {
    while (true) {
      const next = await reader.read();
      if (next.done) break;
      buffer += next.value;
      let index = buffer.indexOf("\n\n");
      while (index >= 0) {
        const frame = buffer.slice(0, index);
        buffer = buffer.slice(index + 2);
        const name = frame.match(/^event: (.+)$/m)?.[1];
        const data = frame.match(/^data: (.+)$/m)?.[1];
        if (name && data) {
          if (name === "message_end") ended = true;
          handle(name, JSON.parse(data));
        }
        index = buffer.indexOf("\n\n");
      }
    }
    if (!ended) throw new Error("回答流已中断，请刷新对话后查看");
  } finally {
    await reader.cancel().catch(() => {});
    reader.releaseLock();
  }
}
