/** Host-side bundle for the h9 execution host. */

import { normalizeConfig } from './lib/config.js'
import { resolveDaemon } from './lib/daemon.js'
import { createTransport } from './lib/provider.js'

/** Cordis plugin name. */
export const name = 'exec-host-h9'

/** Services used to register execution hosts and start the bridge. */
export const inject = ['execHosts', 'subprocess']

/**
 * Register one execution host for each configured hypercube project.
 * @param {import('@deepseek-ai/cordis').Context} ctx
 * @param {unknown} raw
 */
export function apply(ctx, raw) {
  const config = normalizeConfig(raw)
  if (config.hosts.length === 0) return
  const daemon = resolveDaemon(config)
  for (const host of config.hosts) {
    const transport = createTransport(ctx, config, host, daemon)
    ctx.effect(() => ctx.execHosts.register({
      handle: ctx.execHosts.handle(host.handle),
      displayName: host.displayName,
    }, transport), 'exec-host-h9.registration')
  }
}
