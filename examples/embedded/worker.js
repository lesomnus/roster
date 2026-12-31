// Load sqlite3-wasm-go in the same module worker that runs Go.
import './sqlite.js'
import './wasm_exec.js'

const go = new Go()
go.exit = code => postMessage({ code })
const { instance } = await WebAssembly.instantiateStreaming(fetch('./app.wasm'), go.importObject)
await go.run(instance)
close()
