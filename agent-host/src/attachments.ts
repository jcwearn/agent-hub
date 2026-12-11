// Files sent with a message. Each is fetched from the controller and saved
// under /workspace/.attachments/<message>/; images also reach the model as
// image blocks, and the text lists every file so the agent can open it.
import { mkdir, writeFile } from 'node:fs/promises'
import { basename, join } from 'node:path'
import type { SDKUserMessage } from '@anthropic-ai/claude-agent-sdk'
import type { AttachmentRef } from './protocol.ts'

export const attachmentsDir = '.attachments'

/** The images the model reads. */
export const imageTypes = new Set(['image/png', 'image/jpeg', 'image/gif', 'image/webp'])

/** A bigger image only goes to the workspace: the API caps an image at 5 MB
 * once base64-encoded. */
export const maxImageBlock = 3_750_000

type Content = SDKUserMessage['message']['content']
type ImageMediaType = 'image/png' | 'image/jpeg' | 'image/gif' | 'image/webp'

/** Fetches an attachment's bytes, or throws. */
export type FetchAttachment = (id: number) => Promise<Uint8Array>

/** Fetches attachments from the controller's GET /session/attachments/{id}. */
export function controllerAttachments(
  controllerUrl: string,
  token: string,
  fetchFn: typeof fetch = fetch,
): FetchAttachment {
  const base = new URL(controllerUrl)
  base.protocol = base.protocol === 'wss:' ? 'https:' : 'http:'
  return async (id) => {
    const url = new URL(`/session/attachments/${id}`, base)
    const resp = await fetchFn(url, { headers: { Authorization: `Bearer ${token}` } })
    if (!resp.ok) throw new Error(`agent-hub answered ${resp.status}`)
    return new Uint8Array(await resp.arrayBuffer())
  }
}

/** A file name safe to write: its last path element, never hidden or empty. */
export function safeName(name: string, id: number): string {
  const base = [...basename(name.replaceAll('\\', '/'))]
    .filter((c) => c.charCodeAt(0) >= 0x20 && c !== '\x7f')
    .join('')
  if (!base || base === '.' || base === '..') return `attachment-${id}`
  return base.startsWith('.') ? `_${base}` : base
}

const size = (n: number) =>
  n < 1024
    ? `${n} B`
    : n < 1 << 20
      ? `${(n / 1024).toFixed(1)} KB`
      : `${(n / (1 << 20)).toFixed(1)} MB`

/**
 * The message's content: the text alone without attachments, otherwise the
 * image blocks then the text with a list of the files and where they are.
 */
export async function messageContent(
  workspace: string,
  messageId: number,
  text: string,
  refs: AttachmentRef[],
  fetchFn: FetchAttachment,
): Promise<Content> {
  if (!refs.length) return text
  const dir = join(workspace, attachmentsDir, String(messageId))
  await mkdir(dir, { recursive: true })
  const images: Exclude<Content, string>[number][] = []
  const lines: string[] = []
  const used = new Set<string>()
  for (const ref of refs) {
    let name = safeName(ref.name, ref.id)
    if (used.has(name)) name = `${ref.id}-${name}`
    used.add(name)
    const path = join(dir, name)
    let data: Uint8Array
    try {
      data = await fetchFn(ref.id)
      await writeFile(path, data)
    } catch (err) {
      lines.push(`- ${ref.name}: could not be fetched (${String(err)})`)
      continue
    }
    let line = `- ${path} (${ref.mediaType}, ${size(data.length)})`
    if (imageTypes.has(ref.mediaType)) {
      if (data.length <= maxImageBlock) {
        images.push({
          type: 'image',
          source: {
            type: 'base64',
            media_type: ref.mediaType as ImageMediaType,
            data: Buffer.from(data).toString('base64'),
          },
        })
        line += ', shown above'
      } else {
        line += ', too big to show: open the file'
      }
    }
    lines.push(line)
  }
  const list = `Attached files, saved in the workspace:\n${lines.join('\n')}`
  return [...images, { type: 'text', text: text.trim() ? `${text}\n\n${list}` : list }]
}
