// attach_screenshot's gate: the path comes from the agent, so only a regular
// image file inside the workspace is read, never through a symlink, never
// from HOME or a .git directory. The image type comes from the bytes.
import { constants } from 'node:fs'
import { lstat, open, realpath } from 'node:fs/promises'
import { isAbsolute, relative, resolve, sep } from 'node:path'
import { imageTypes, maxImageBlock } from './attachments.ts'

export type WorkspaceImage = { data: string; mimeType: string } | { error: string }

/** Directories inside the workspace whose files are never sent. */
const refusedDirs = new Set(['.home', '.git'])

/** The image type from the file's first bytes, or '' if none of the four. */
export function sniffImage(b: Uint8Array): string {
  const at = (i: number, s: number[]) => s.every((v, j) => b[i + j] === v)
  if (at(0, [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a])) return 'image/png'
  if (at(0, [0xff, 0xd8, 0xff])) return 'image/jpeg'
  if (at(0, [0x47, 0x49, 0x46, 0x38])) return 'image/gif'
  if (at(0, [0x52, 0x49, 0x46, 0x46]) && at(8, [0x57, 0x45, 0x42, 0x50])) return 'image/webp'
  return ''
}

export async function readWorkspaceImage(workspace: string, p: string): Promise<WorkspaceImage> {
  let root: string
  try {
    root = await realpath(workspace)
  } catch {
    return { error: 'the workspace is missing' }
  }
  const target = resolve(root, p)
  const rel = relative(root, target)
  if (!rel || rel.startsWith('..') || isAbsolute(rel)) {
    return { error: `${p} is not inside ${workspace}` }
  }
  const parts = rel.split(sep)
  if (parts.some((part) => refusedDirs.has(part))) {
    return { error: `files under .home or .git are not sent` }
  }
  // No component may be a symlink: each is checked from the root down.
  let dir = root
  for (const part of parts) {
    dir = `${dir}${sep}${part}`
    let st
    try {
      st = await lstat(dir)
    } catch {
      return { error: `${p} does not exist` }
    }
    if (st.isSymbolicLink()) return { error: `${p} goes through a symlink` }
  }
  let fh
  try {
    fh = await open(target, constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK)
  } catch {
    return { error: `${p} cannot be opened` }
  }
  try {
    const st = await fh.stat()
    if (!st.isFile()) return { error: `${p} is not a regular file` }
    if (st.size > maxImageBlock) {
      return { error: `${p} is over ${maxImageBlock} bytes; take a smaller screenshot` }
    }
    const buf = Buffer.alloc(st.size)
    const { bytesRead } = await fh.read(buf, 0, st.size, 0)
    const bytes = buf.subarray(0, bytesRead)
    const mimeType = sniffImage(bytes)
    if (!imageTypes.has(mimeType)) return { error: `${p} is not a PNG, JPEG, GIF or WebP image` }
    return { data: bytes.toString('base64'), mimeType }
  } finally {
    await fh.close()
  }
}
