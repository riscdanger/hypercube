import assert from 'node:assert/strict'
import os from 'node:os'
import path from 'node:path'
import test from 'node:test'

import { normalizeConfig } from '../lib/config.js'

test('uses defaults when no config is given', () => {
  assert.deepEqual(normalizeConfig(undefined), {
    hypercube: 'hypercube',
    hypercubeDir: undefined,
    h9: undefined,
    daemon: undefined,
    hosts: [],
  })
})

test('normalizes a host and expands home paths', () => {
  const config = normalizeConfig({
    hypercube: '~/bin/hypercube',
    hypercubeDir: '~/src/hypercube',
    h9: '~/bin/h9',
    daemon: '~/daemon.js',
    hosts: [{ handle: 'h9-test', displayName: 'h9 test', project: '~/work' }],
  })
  assert.equal(config.hypercube, path.join(os.homedir(), 'bin/hypercube'))
  assert.equal(config.hypercubeDir, path.join(os.homedir(), 'src/hypercube'))
  assert.equal(config.h9, path.join(os.homedir(), 'bin/h9'))
  assert.equal(config.daemon, path.join(os.homedir(), 'daemon.js'))
  assert.deepEqual(config.hosts, [{
    handle: 'h9-test',
    displayName: 'h9 test',
    project: path.join(os.homedir(), 'work'),
    schematic: 'dshhost',
  }])
})

test('rejects duplicate handles and relative projects', () => {
  assert.throws(() => normalizeConfig({
    hosts: [
      { handle: 'h9', displayName: 'one', project: '/one' },
      { handle: 'h9', displayName: 'two', project: '/two' },
    ],
  }), /duplicates h9/)
  assert.throws(() => normalizeConfig({
    hosts: [{ handle: 'h9', displayName: 'h9', project: 'relative' }],
  }), /absolute path/)
})

test('rejects unknown fields and schematic paths', () => {
  assert.throws(() => normalizeConfig({ nope: true }), /unknown field nope/)
  assert.throws(() => normalizeConfig({
    hosts: [{ handle: 'h9', displayName: 'h9', project: '/work', schematic: '../x' }],
  }), /schematic name/)
})
