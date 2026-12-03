#!/usr/bin/env node
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { headlessSource, prepareComponentSources } from './component-source-inputs.mjs'
import { prepareBackendSource } from './backend-source-inputs.mjs'
import { historicalPanelUpdateID } from './component-frontend-manifest.mjs'
import { readSourceProjection } from './source-references.mjs'

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
prepareBackendSource(repoRoot)
const sourceInputs = prepareComponentSources(repoRoot)

const args = process.argv.slice(2)

function readArg(name, fallback = '') {
  const inline = args.find((arg) => arg.startsWith(`${name}=`))
  if (inline) return inline.slice(name.length + 1)
  const index = args.indexOf(name)
  if (index >= 0 && index + 1 < args.length) {
    const value = args[index + 1]
    // A flag token here means the value was omitted (PowerShell drops
    // empty-string arguments); fall back instead of consuming the flag.
    if (!value.startsWith('--')) return value
  }
  return fallback
}

function hasFlag(name) {
  return args.includes(name)
}

function fail(message) {
  console.error(message)
  process.exit(1)
}

const componentsDir = path.resolve(repoRoot, readArg('--components-dir', 'components'))
const outputPath = path.resolve(repoRoot, readArg('--out', 'app/components_generated.go'))
const commandOutputPath = path.resolve(repoRoot, readArg('--cmd-out', 'cmd/optional_commands_generated.go'))
const brokerOutputPath = path.resolve(repoRoot, readArg('--broker-out', 'cmd/solovey-privileged-broker/components_generated.go'))
const modulePath = readArg('--module', readSourceProjection(repoRoot).modules.product)
const profile = (readArg('--profile', process.env.SOLOVEY_UI_PROFILE || 'full') || 'full').toLowerCase()
const selectedArg = readArg('--selected-ids', process.env.SOLOVEY_UI_COMPONENT_IDS || '')

if (!fs.existsSync(componentsDir)) {
  fail(`components directory not found: ${componentsDir}`)
}

function readManifests() {
  return fs.readdirSync(componentsDir, { withFileTypes: true })
    .filter((entry) => entry.isDirectory())
    .map((entry) => {
      const manifestPath = path.join(componentsDir, entry.name, 'component.json')
      if (!fs.existsSync(manifestPath)) return null

      let manifest
      try {
        manifest = JSON.parse(fs.readFileSync(manifestPath, 'utf8'))
      } catch (error) {
        fail(`invalid component manifest ${manifestPath}: ${error.message}`)
      }

      if (!manifest?.id) fail(`component manifest ${manifestPath} is missing id`)
      if (manifest.id === historicalPanelUpdateID) return null
      return {
        id: String(manifest.id),
        dirName: entry.name,
        delivery: String(manifest.delivery || 'in-process'),
        cliEntries: readStringArray(manifest.cli?.entries ?? [], `component ${manifest.id} cli.entries`),
        brokerEntries: readStringArray(manifest.privilegedBroker?.entries ?? [], `component ${manifest.id} privilegedBroker.entries`),
      }
    })
    .filter(Boolean)
    .sort((left, right) => left.id.localeCompare(right.id))
}

const manifests = readManifests()
const manifestByID = new Map(manifests.map((manifest) => [manifest.id, manifest]))

const selectedIDs = selectedArg
  .split(',')
  .map((id) => id.trim())
  .filter(Boolean)

for (const id of selectedIDs) {
  if (!manifestByID.has(id)) {
    fail(`unknown component id in --selected-ids: ${id}`)
  }
}

const selected = profile === 'core' || profile === 'minimal'
  ? []
  : selectedIDs.length > 0
    ? selectedIDs.map((id) => manifestByID.get(id))
    : manifests

const inProcess = selected.filter((manifest) => manifest.delivery === 'in-process')
const imports = inProcess.map((manifest) => `\t_ "${modulePath}/components/${manifest.dirName}"`)

const commandImports = selected
  .flatMap((manifest) =>
    manifest.cliEntries.map((entry) => `\t_ "${modulePath}/components/${manifest.dirName}/${entry}"`),
  )

const brokerImports = selected
  .flatMap((manifest) =>
    manifest.brokerEntries.map((entry) => `\t_ "${modulePath}/components/${manifest.dirName}/${entry}"`),
  )

// OpenWrt package helpers see only shipped owners. Unpackaged headless
// descriptors belong to Full Panel composition, not package recovery.
const headlessIDs = new Set(sourceInputs.sources.filter(headlessSource).map(source => source.id))
const packageImports = inProcess.filter(manifest => !headlessIDs.has(manifest.id))
  .map(manifest => `\t_ "${modulePath}/components/${manifest.dirName}"`)
const importBlock = packageImports.length > 0
  ? `import (\n${packageImports.join('\n')}\n)\n\n`
  : ''

// Only the selected Panel profile links the concrete history adapter.
// The Panel composition root supplies its existing snapshot owner.
const withObservation = inProcess.some((manifest) => manifest.id === 'observability-extra')
const appImports = [
  ...imports,
  `\t"${modulePath}/service"`,
  ...(withObservation ? [`\t"${modulePath}/service/observability"`] : []),
]
const observationFactory = withObservation
  ? ' = func(server service.ServerService) observationOwner {\n' +
    '\treturn &observability.PanelService{ServerService: server}\n}'
  : ''
const generated = `// Code generated by scripts/generate-component-imports.mjs; DO NOT EDIT.\n` +
  `//go:build !minimal\n\n` +
  `package app\n\n` +
  `import (\n${appImports.join('\n')}\n)\n\n` +
  `const soloveyGeneratedComponentImports = true\n\n` +
  `var newSelectedObservationOwner func(service.ServerService) observationOwner${observationFactory}\n`

const outputs = [
  [outputPath, generated],
  [commandOutputPath, generateCommandImports(commandImports)],
  [brokerOutputPath, generateBrokerImports(brokerImports)],
  ...['solovey-openwrt-preservation', 'solovey-openwrt-lifecycle'].map((command) => [
    path.join(repoRoot, 'cmd', command, 'components_generated.go'),
    (`// Code generated by scripts/generate-component-imports.mjs; DO NOT EDIT.\n` +
    `//go:build linux && !minimal\n\npackage main\n\n` + importBlock).trimEnd() + '\n',
  ]),
]

if (hasFlag('--check')) {
  for (const [file, expected] of outputs) {
    if (!fs.existsSync(file) || fs.readFileSync(file, 'utf8') !== expected) {
      fail(`generated source is stale: ${path.relative(repoRoot, file).replaceAll(path.sep, '/')}`)
    }
  }
} else if (!hasFlag('--dry-run')) {
  for (const [file, content] of outputs) {
    fs.mkdirSync(path.dirname(file), { recursive: true })
    fs.writeFileSync(file, content)
  }
}

console.log(`generated ${path.relative(repoRoot, outputPath).replaceAll(path.sep, '/')} with ${imports.length} in-process component import(s)`)
console.log(`generated ${path.relative(repoRoot, commandOutputPath).replaceAll(path.sep, '/')} with ${commandImports.length} optional command import(s)`)
console.log(`generated ${path.relative(repoRoot, brokerOutputPath).replaceAll(path.sep, '/')} with ${brokerImports.length} privileged broker import(s)`)

function readStringArray(value, label) {
  if (!Array.isArray(value)) {
    fail(`${label} must be an array`)
  }
  for (const item of value) {
    if (typeof item !== 'string' || !/^[A-Za-z0-9_./-]+$/.test(item) || item.includes('..')) {
      fail(`${label} contains invalid entry: ${item}`)
    }
  }
  return value
}

function generateCommandImports(commandImports) {
  const importBlock = commandImports.length > 0
    ? `import (\n${commandImports.join('\n')}\n)\n\n`
    : ''

  return `// Code generated by scripts/generate-component-imports.mjs; DO NOT EDIT.\n` +
    `//go:build !minimal\n\n` +
    `package cmd\n\n` +
    importBlock +
    `const soloveyGeneratedOptionalCommandImports = true\n`
}

function generateBrokerImports(brokerImports) {
  const importBlock = brokerImports.length > 0
    ? `import (\n${brokerImports.join('\n')}\n)\n\n`
    : ''

  return `// Code generated by scripts/generate-component-imports.mjs; DO NOT EDIT.\n` +
    `//go:build !minimal\n\n` +
    `package main\n\n` +
    importBlock +
    `const soloveyGeneratedPrivilegedBrokerImports = true\n`
}
