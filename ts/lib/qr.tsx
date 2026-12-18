import qrcode from 'qrcode-generator'
import type React from 'react'

/**
 * Qr is a QR code of `value`, drawn as SVG in the page.
 *
 * What it is drawn of is an authenticator app's `otpauth://` address, and the
 * seed is in it: so it is made here and sent nowhere -- no image service, no
 * request of any kind. `qrcode-generator` holds no dependencies of its own and
 * is Kazuhiko Arase's encoder that most others descend from; only its matrix is
 * read (`isDark`), and the SVG is React's, so nothing of its markup is put in
 * the page as HTML.
 *
 * The address roster answers is ASCII -- its label and its query are escaped
 * -- so the encoder's default bytes are the address's bytes.
 */
export function Qr({ value, label }: { value: string; label: string }): React.ReactNode {
	const q = qrcode(0, 'M')
	q.addData(value)
	q.make()

	// Four modules of quiet zone on each side, which a scanner needs.
	const quiet = 4
	const n = q.getModuleCount()
	let d = ''
	for (let row = 0; row < n; row++) {
		for (let col = 0; col < n; col++) {
			if (q.isDark(row, col)) d += `M${col + quiet} ${row + quiet}h1v1h-1z`
		}
	}

	const size = n + quiet * 2
	return (
		<svg
			role="img"
			aria-label={label}
			viewBox={`0 0 ${size} ${size}`}
			width={size * 4}
			height={size * 4}
			shapeRendering="crispEdges"
			data-qr=""
		>
			<rect width={size} height={size} fill="#fff" />
			<path d={d} fill="#000" />
		</svg>
	)
}
