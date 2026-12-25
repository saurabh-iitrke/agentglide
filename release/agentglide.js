#!/usr/bin/env node
// Runs the ready-made program for this computer.
const { spawn } = require('node:child_process')
const { constants } = require('node:os')
const { join } = require('node:path')

const program = join(__dirname, `agentglide-${process.platform}-${process.arch}`)
const child = spawn(program, process.argv.slice(2), { stdio: 'inherit' })
for (const signal of ['SIGINT', 'SIGTERM', 'SIGHUP']) process.on(signal, () => child.kill(signal))
child.on('error', (e) => {
  console.error(`agentglide: cannot run on ${process.platform} ${process.arch}: ${e.message}`)
  process.exit(1)
})
child.on('exit', (code, signal) => process.exit(signal ? 128 + constants.signals[signal] : code))
