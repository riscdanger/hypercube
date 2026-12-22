/** Validation and path handling for the h9 execution host's configuration. */

import os from 'node:os'
import path from 'node:path'

const schematicName = /^[A-Za-z0-9][A-Za-z0-9._-]*$/
const configFields = new Set(['hypercube', 'hypercubeDir', 'h9', 'daemon', 'hosts'])
const hostFields = new Set(['handle', 'displayName', 'project', 'schematic'])

/**
 * Expand a leading ~ in a path.
 * @param {string} value
 * @returns {string}
 */
export function expandHome(value) {
  if (value === '~') return os.homedir()
  if (value.startsWith('~/')) return path.join(os.homedir(), value.slice(2))
  return value
}

function required(value, name) {
  if (typeof value !== 'string' || value.trim() === '') {
    throw new TypeError(`exec-host-h9: ${name} must be a non-empty string`)
  }
  return value
}

function optionalString(value, name) {
  return value === undefined ? undefined : required(value, name)
}

function absolutePath(value, name) {
  const resolved = path.normalize(expandHome(required(value, name)))
  if (!path.isAbsolute(resolved)) {
    throw new TypeError(`exec-host-h9: ${name} must be an absolute path`)
  }
  return resolved
}

function object(value, name) {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) {
    throw new TypeError(`exec-host-h9: ${name} must be an object`)
  }
  return value
}

function onlyFields(value, allowed, name) {
  for (const field of Object.keys(value)) {
    if (!allowed.has(field)) throw new TypeError(`exec-host-h9: ${name} has unknown field ${field}`)
  }
}

function normalizeHost(raw, index) {
  const name = `hosts[${index}]`
  const value = object(raw, name)
  onlyFields(value, hostFields, name)
  const schematic = optionalString(value.schematic, `${name}.schematic`) ?? 'dshhost'
  if (!schematicName.test(schematic)) {
    throw new TypeError(`exec-host-h9: ${name}.schematic must be a hypercube schematic name`)
  }
  return {
    handle: required(value.handle, `${name}.handle`),
    displayName: required(value.displayName, `${name}.displayName`),
    project: absolutePath(value.project, `${name}.project`),
    schematic,
  }
}

/**
 * Validate the bundle row's config.
 * @param {unknown} raw
 * @returns {{
 *   hypercube: string,
 *   hypercubeDir: string | undefined,
 *   h9: string | undefined,
 *   daemon: string | undefined,
 *   hosts: {
 *     handle: string,
 *     displayName: string,
 *     project: string,
 *     schematic: string,
 *   }[],
 * }}
 */
export function normalizeConfig(raw) {
  const value = raw === undefined || raw === null ? {} : object(raw, 'config')
  onlyFields(value, configFields, 'config')
  const hypercube = optionalString(value.hypercube, 'hypercube') ?? 'hypercube'
  const rawHosts = value.hosts === undefined ? [] : value.hosts
  if (!Array.isArray(rawHosts)) throw new TypeError('exec-host-h9: hosts must be an array')
  const hosts = rawHosts.map(normalizeHost)
  const handles = new Set()
  for (const [index, host] of hosts.entries()) {
    if (handles.has(host.handle)) {
      throw new TypeError(`exec-host-h9: hosts[${index}].handle duplicates ${host.handle}`)
    }
    handles.add(host.handle)
  }
  return {
    hypercube: expandHome(hypercube),
    hypercubeDir: value.hypercubeDir === undefined
      ? undefined
      : absolutePath(value.hypercubeDir, 'hypercubeDir'),
    h9: value.h9 === undefined ? undefined : expandHome(required(value.h9, 'h9')),
    daemon: value.daemon === undefined ? undefined : absolutePath(value.daemon, 'daemon'),
    hosts,
  }
}
