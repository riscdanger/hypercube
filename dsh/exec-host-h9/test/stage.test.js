import assert from 'node:assert/strict'
import { access, mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises'
import os from 'node:os'
import path from 'node:path'
import test from 'node:test'

import { stageDaemon } from '../lib/stage.js'

test('stages the daemon and creates the data ignore file', async () => {
  const root = await mkdtemp(path.join(os.tmpdir(), 'exec-host-h9-'))
  try {
    const project = path.join(root, 'project')
    const source = path.join(root, 'daemon.js')
    await mkdir(project)
    await writeFile(source, '// first\n')

    const target = await stageDaemon(project, 'dshhost', source)
    assert.equal(target, path.join(project, '.hypercube', 'dshhost', 'home', 'dsh-daemon.js'))
    assert.equal(await readFile(target, 'utf8'), '// first\n')
    assert.equal(await readFile(path.join(project, '.hypercube', '.gitignore'), 'utf8'), '*\n')

    await writeFile(source, '// second\n')
    await stageDaemon(project, 'dshhost', source)
    assert.equal(await readFile(target, 'utf8'), '// second\n')
  } finally {
    await rm(root, { recursive: true, force: true })
  }
})

test('keeps an existing data ignore file', async () => {
  const root = await mkdtemp(path.join(os.tmpdir(), 'exec-host-h9-'))
  try {
    const project = path.join(root, 'project')
    const source = path.join(root, 'daemon.js')
    await mkdir(path.join(project, '.hypercube'), { recursive: true })
    await writeFile(path.join(project, '.hypercube', '.gitignore'), 'keep\n')
    await writeFile(source, '// daemon\n')
    await stageDaemon(project, 'dshhost', source)
    assert.equal(await readFile(path.join(project, '.hypercube', '.gitignore'), 'utf8'), 'keep\n')
  } finally {
    await rm(root, { recursive: true, force: true })
  }
})

test('refuses a project that is not there', async () => {
  const root = await mkdtemp(path.join(os.tmpdir(), 'exec-host-h9-'))
  try {
    const project = path.join(root, 'missing')
    const source = path.join(root, 'daemon.js')
    await writeFile(source, '// daemon\n')
    await assert.rejects(stageDaemon(project, 'dshhost', source), /does not exist/)
    await assert.rejects(access(project))
  } finally {
    await rm(root, { recursive: true, force: true })
  }
})
