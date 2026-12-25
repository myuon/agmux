// When the API cannot process an image, Claude Code emits a synthetic assistant
// text "API Error: an image in the conversation could not be processed and was
// removed. Re-read the file with a different approach if you still need it."
// The last sentence is guidance for the model, so drop it for display and keep
// only the fact that the image was removed.
const MEDIA_REMOVED_HINT = /^(API Error: an? [\s\S]*? in the conversation could not be processed and was removed\.)\s+Re-read the file with a different approach if you still need it\.?\s*$/;

export function stripMediaRemovedHint(text: string): string {
  const m = text.match(MEDIA_REMOVED_HINT);
  return m ? m[1] : text;
}
