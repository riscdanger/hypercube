/** Locate the execution-host daemon that matches the running DSH. */

import { createRequire } from 'node:module'

const require = createRequire(import.meta.url)

/**
 * Resolve the daemon entry beside the running DSH installation.
 * @param {{ daemon?: string }} config
 * @param {NodeJS.ProcessEnv} [env]
 * @returns {string}
 */
export function resolveDaemon(config, env = process.env) {
  if (config.daemon !== undefined) return config.daemon
  let cause
  if (env.DSH_INSTALL_DIR !== undefined) {
    try {
      return require.resolve('@deepseek-ai/dsh-exec-host/daemon.js', { paths: [env.DSH_INSTALL_DIR] })
    } catch (error) {
      cause = error
    }
  }
  try {
    return require.resolve('@deepseek-ai/dsh-exec-host/daemon.js')
  } catch (error) {
    cause ??= error
  }
  throw new Error(
    'exec-host-h9: cannot find @deepseek-ai/dsh-exec-host/daemon.js. '
    + 'Set the bundle row\'s daemon path, or run DSH with DSH_INSTALL_DIR set.',
    { cause },
  )
}
