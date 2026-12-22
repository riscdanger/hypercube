import assert from 'node:assert/strict'
import { mkdtemp, mkdir, readFile, rm, writeFile } from 'node:fs/promises'
import os from 'node:os'
import path from 'node:path'
import { PassThrough } from 'node:stream'
import test from 'node:test'

import { apply } from '../index.js'

function fakeContext(done = new Promise(() => {})) {
  const registrations = []
  const spawns = []
  const calls = []
  let terminated = 0
  const ctx = {
    effect(callback) {
      callback()
    },
    execHosts: {
      handle(value) {
        return value
      },
      register(info, transport) {
        registrations.push({ info, transport })
        return () => {}
      },
    },
    subprocess: {
      async resolveExecutable(command, env, signal) {
        calls.push({ command, env, signal })
        return `resolved:${command}`
      },
      spawn(spec) {
        const child = {
          stdin: new PassThrough(),
          stdout: new PassThrough(),
          done,
          collected: { stderr: { readFrom: () => ({ text: 'bridge failed' }) } },
          terminate() {
            terminated += 1
          },
        }
        spawns.push({ spec, child })
        return child
      },
    },
  }
  return { ctx, registrations, spawns, calls, terminated: () => terminated }
}

test('registers a host and opens its h9 channel', async () => {
  const root = await mkdtemp(path.join(os.tmpdir(), 'exec-host-h9-'))
  try {
    const project = path.join(root, 'project')
    const daemon = path.join(root, 'daemon.js')
    await mkdir(project)
    await writeFile(daemon, '// daemon\n')
    const fake = fakeContext()
    apply(fake.ctx, {
      hypercube: '~/bin/hypercube',
      hypercubeDir: '~/src/hypercube',
      h9: '~/bin/h9',
      daemon,
      hosts: [{ handle: 'h9-test', displayName: 'h9 test', project }],
    })

    assert.equal(fake.registrations.length, 1)
    assert.deepEqual(fake.registrations[0].info, { handle: 'h9-test', displayName: 'h9 test' })
    const signal = new AbortController().signal
    const channel = await fake.registrations[0].transport.open({ signal, killGraceMs: 2000 })
    assert.equal(fake.spawns.length, 1)
    const { spec, child } = fake.spawns[0]
    assert.deepEqual(spec.argv, [
      `resolved:${path.join(os.homedir(), 'bin/hypercube')}`,
      'run',
      'dshhost',
    ])
    assert.equal(spec.cwd, project)
    assert.deepEqual(spec.env, {
      HYPERCUBE: path.join(os.homedir(), 'src/hypercube'),
      H9: path.join(os.homedir(), 'bin/h9'),
    })
    assert.equal(spec.stdio.stdin, 'pipe')
    assert.equal(spec.stdio.stdout, 'pipe')
    assert.equal(spec.signal, signal)
    assert.equal(channel.input, child.stdout)
    assert.equal(channel.output, child.stdin)
    assert.equal(channel.security.kind, 'authenticated-transport')
    assert.equal(await readFile(path.join(project, '.hypercube', 'dshhost', 'home', 'dsh-daemon.js'), 'utf8'), '// daemon\n')
    channel.close()
    assert.equal(fake.terminated(), 1)
  } finally {
    await rm(root, { recursive: true, force: true })
  }
})

test('reports an exited bridge with its diagnostic', async () => {
  const root = await mkdtemp(path.join(os.tmpdir(), 'exec-host-h9-'))
  try {
    const project = path.join(root, 'project')
    const daemon = path.join(root, 'daemon.js')
    await mkdir(project)
    await writeFile(daemon, '// daemon\n')
    const fake = fakeContext(Promise.resolve({ exitCode: 1, signal: null }))
    apply(fake.ctx, {
      daemon,
      hosts: [{ handle: 'h9-test', displayName: 'h9 test', project }],
    })
    const channel = await fake.registrations[0].transport.open({
      signal: new AbortController().signal,
      killGraceMs: 2000,
    })
    const ended = await channel.ended
    assert.equal(ended instanceof Error, true)
    assert.match(ended.message, /exited with code 1: bridge failed/)
  } finally {
    await rm(root, { recursive: true, force: true })
  }
})

test('does nothing without configured hosts', () => {
  const fake = fakeContext()
  apply(fake.ctx, {})
  assert.equal(fake.registrations.length, 0)
  assert.equal(fake.spawns.length, 0)
})
