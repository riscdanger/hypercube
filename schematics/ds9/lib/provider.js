/** The process transport that makes hypercube's h9 machine an execution host. */

import { stageDaemon } from './stage.js'

const stderrBytes = 64 * 1024

function childEnv(config) {
  const env = {}
  if (config.hypercubeDir !== undefined) env.HYPERCUBE = config.hypercubeDir
  if (config.h9 !== undefined) env.H9 = config.h9
  return env
}

/**
 * Create the transport for one configured project.
 * @param {import('@deepseek-ai/cordis').Context} ctx
 * @param {ReturnType<import('./config.js').normalizeConfig>} config
 * @param {{ handle: string, displayName: string, project: string, schematic: string }} host
 * @param {string} daemon
 */
export function createTransport(ctx, config, host, daemon) {
  const env = childEnv(config)
  return {
    async open(context) {
      context.signal.throwIfAborted()
      await stageDaemon(host.project, host.schematic, daemon)
      context.signal.throwIfAborted()

      let executable
      try {
        executable = await ctx.subprocess.resolveExecutable(config.hypercube, env, context.signal)
      } catch (error) {
        context.signal.throwIfAborted()
        throw new Error(
          `exec-host-h9: cannot find the hypercube executable ${JSON.stringify(config.hypercube)}. `
          + 'Set it in the bundle row or put it on PATH.',
          { cause: error },
        )
      }

      const child = ctx.subprocess.spawn({
        argv: [executable, 'run', host.schematic],
        cwd: host.project,
        stdio: { stdin: 'pipe', stdout: 'pipe', stderr: { maxBytes: stderrBytes } },
        env,
        graceMs: context.killGraceMs,
        signal: context.signal,
      })
      if (child.stdin === undefined || child.stdout === undefined) {
        child.terminate()
        throw new Error('exec-host-h9: the subprocess provider dropped a piped stream')
      }

      const diagnostic = () => child.collected.stderr?.readFrom(0).text.trim() ?? ''
      const failure = (message) => {
        const detail = diagnostic()
        return new Error(detail === '' ? message : `${message}: ${detail}`)
      }
      const ended = child.done.then(
        (outcome) => failure(
          `h9 execution host "${host.displayName}" exited with ${outcome.signal ?? `code ${outcome.exitCode}`}`,
        ),
        (error) => failure(
          `h9 execution host "${host.displayName}" failed: `
          + (error instanceof Error ? error.message : String(error)),
        ),
      )

      return {
        input: child.stdout,
        output: child.stdin,
        security: { kind: 'authenticated-transport' },
        ended,
        close: () => child.terminate(),
      }
    },
  }
}
