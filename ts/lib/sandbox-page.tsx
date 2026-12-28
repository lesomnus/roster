import { SandboxOverlay, SandboxScreen, type Boot, type Sandbox as Runtime } from '@lesomnus/payday/react/sandbox'
import { StrictMode, useEffect, useMemo } from 'react'
import { createRoot } from 'react-dom/client'
import { connect, type Sandbox } from './sandbox.js'
import { server } from './sandbox-server.js'

// Keep the runtime mounted while either console redraws its own root on sign-in.
export function start(): Promise<Sandbox> {
	const opts = {
		server,
		cache: 'roster-sandbox',
		cacheProgress: false,
		// Initialising both databases and their examples can take over ten seconds.
		readyTimeoutMs: 60_000,
	}
	const root = createRoot(document.body.appendChild(document.createElement('div')))
	return new Promise(resolve => {
		root.render(
			<StrictMode>
				<SandboxScreen opts={opts}>
					{(box, phase) => <Running box={box} boot={phase.boot} ready={resolve} />}
				</SandboxScreen>
			</StrictMode>,
		)
	})
}

function Running({ box, boot, ready }: { box: Runtime; boot: Boot | undefined; ready: (sandbox: Sandbox) => void }) {
	const { runtime, sandbox } = useMemo(() => connect(box), [box])
	useEffect(() => ready(sandbox), [ready, sandbox])
	return <SandboxOverlay sandbox={runtime} boot={boot} corner="bottom-right"
		onGeneration={() => location.replace(import.meta.env.BASE_URL)} />
}
