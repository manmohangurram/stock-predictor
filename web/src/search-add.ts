import { api, type Hit } from "./api";

export async function ensureSearchHit(hit: Hit, watched: Set<string>): Promise<void> {
  if (hit.class === "mutual_fund") {
    try {
      await api.addInstrument(hit.code, hit.name, hit.class);
    } catch (e) {
      if (!String(e).toLowerCase().includes("is archived")) throw e;
    }
    return;
  }
  if (watched.has(hit.code)) return;
  try {
    await api.addWatch(hit.code, hit.name, hit.class);
  } catch (e) {
    // Already watching or already in the book is fine: the page is what we want.
    const text = String(e).toLowerCase();
    if (!text.includes("in the book") && !text.includes("already watching")) throw e;
  }
}
