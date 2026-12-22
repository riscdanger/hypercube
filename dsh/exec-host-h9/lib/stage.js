/** Put the daemon where the machine's run line finds it. */

import { randomUUID } from 'node:crypto'
import { promises as fs } from 'node:fs'
import path from 'node:path'

/**
 * Copy the daemon into the project's machine home atomically.
 * @param {string} project - absolute hypercube project directory
 * @param {string} schematic - hypercube schematic name
 * @param {string} daemon - absolute daemon path on the host
 * @returns {Promise<string>} the daemon path inside the machine's home
 */
export async function stageDaemon(project, schematic, daemon) {
  let stats
  try {
    stats = await fs.stat(project)
  } catch (error) {
    if (error.code === 'ENOENT') {
      throw new Error(`exec-host-h9: project ${project} does not exist`, { cause: error })
    }
    throw error
  }
  if (!stats.isDirectory()) throw new Error(`exec-host-h9: project ${project} is not a directory`)

  const data = path.join(project, '.hypercube')
  let hasData = true
  try {
    await fs.access(data)
  } catch (error) {
    if (error.code !== 'ENOENT') throw error
    hasData = false
  }

  const home = path.join(data, schematic, 'home')
  await fs.mkdir(home, { recursive: true, mode: 0o755 })
  if (!hasData) await fs.writeFile(path.join(data, '.gitignore'), '*\n', { mode: 0o644 })

  const bytes = await fs.readFile(daemon)
  const target = path.join(home, 'dsh-daemon.js')
  const temporary = path.join(home, `.dsh-daemon.${process.pid}.${randomUUID()}.tmp`)
  try {
    await fs.writeFile(temporary, bytes, { mode: 0o644 })
    await fs.rename(temporary, target)
  } catch (error) {
    await fs.rm(temporary, { force: true })
    throw error
  }
  return target
}
