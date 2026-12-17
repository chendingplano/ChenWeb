export const apiModel = (value: string) => /^google:gemini-[a-z0-9._-]+$/i.test(value) &&
  !/-(?:computer-use|robotics|tts|image|embedding|live|native-audio|deep-research|audio|video|transcribe|nano-banana)(?:-|$)/i.test(value);

interface Model { name: string; displayName?: string; supportedGenerationMethods?: string[] }

export async function apiModels(key: string, load: (url: URL, init: RequestInit) => Promise<Response>) {
  const url = new URL("https://generativelanguage.googleapis.com/v1beta/models");
  url.searchParams.set("pageSize", "1000");
  const response = await load(url, { headers: { "x-goog-api-key": key }, redirect: "error", signal: AbortSignal.timeout(15000) });
  if (!response.ok) throw new Error();
  const { models } = await response.json() as { models: Model[] };
  return models.filter(m => m.supportedGenerationMethods?.includes("generateContent"))
    .map(m => {
      const id = m.name.replace(/^models\//, "");
      return { value: "google:" + id, displayName: m.displayName || id, description: id };
    }).filter(m => apiModel(m.value));
}
