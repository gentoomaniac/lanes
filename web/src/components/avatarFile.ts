export const AVATAR_TYPES = ["image/png", "image/jpeg", "image/gif", "image/webp"];
const AVATAR_MAX_BYTES = 5 << 20;

/** Why the server would refuse the picture as an avatar or bot icon, or null when it will take it. */
export function avatarFileProblem(file: File): string | null {
  if (!AVATAR_TYPES.includes(file.type)) return "The picture must be a PNG, JPEG, GIF or WebP image.";
  if (file.size > AVATAR_MAX_BYTES) return "The picture is larger than 5 MB.";
  return null;
}
