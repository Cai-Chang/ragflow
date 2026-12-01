// Deletions retain the server's per-conversation ownership checks. Return each
// outcome so the UI can clear successful rows and keep failed selections.
export async function deleteConversationBatch(
  ids: string[],
  remove: (id: string) => Promise<unknown>,
) {
  const deleted = new Set<string>();
  const failed = new Set<string>();
  const unique = [...new Set(ids)];
  for (let offset = 0; offset < unique.length; offset += 5) {
    const batch = unique.slice(offset, offset + 5);
    const results = await Promise.allSettled(batch.map((id) => remove(id)));
    results.forEach((result, index) => {
      (result.status === "fulfilled" ? deleted : failed).add(batch[index]);
    });
  }
  return { deleted, failed };
}
