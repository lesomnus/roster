// A relying party for docker/door.sh. Send only the verdict to the caller.
import { createPublicKey, verify } from 'node:crypto'
import { createServer } from 'node:http'

const jwks = 'http://door-issuer:4186/.well-known/jwks.json'
const decode = value => JSON.parse(Buffer.from(value, 'base64url'))
const readers = new Set(['owner@lab.staff.example'])

async function checkedEmail(token, method, audience) {
	const parts = token.split('.')
	if (parts.length !== 3) return false
	const [header, payload, signature] = parts
	const { typ, alg, kid } = decode(header)
	if (typ !== 'door-assertion+jwt' || alg !== 'ES256' || !kid) return false
	const response = await fetch(jwks, { redirect: 'error', signal: AbortSignal.timeout(3000) })
	if (!response.ok) return false
	const { keys } = await response.json()
	const jwk = keys.find(key => key.kid === kid)
	if (jwk?.kty !== 'EC' || jwk.crv !== 'P-256' || jwk.alg !== alg || jwk.use !== 'sig' || 'd' in jwk) return false
	const key = createPublicKey({ key: jwk, format: 'jwk' })
	if (!verify('sha256', Buffer.from(header + '.' + payload),
		{ key, dsaEncoding: 'ieee-p1363' }, Buffer.from(signature, 'base64url'))) return false

	const c = decode(payload)
	const now = Math.floor(Date.now() / 1000)
	return c.iss === 'https://door.example.test' && c.aud === audience &&
		c.sub === process.env.EXPECT_SUB && c.tenant_id === process.env.EXPECT_TENANT &&
		c.host === 'wiki.behind.test' && c.method === method &&
		c.iat <= now && now < c.exp && c.exp - c.iat <= 30 &&
		!('groups' in c) && !('identities' in c) &&
		c.email_verified === true && typeof c.email === 'string' && c.email
}

createServer(async (req, res) => {
	const headers = req.headers
	const downstream = req.url === '/downstream'
	const user = downstream ? undefined : process.env.EXPECT_SUB
	if (headers.authorization || headers['x-auth-request-user'] !== user ||
		headers['x-auth-request-email'] || headers['x-auth-request-groups'] || headers['x-auth-request-preferred-username']) {
		return res.writeHead(400).end()
	}
	const token = headers['x-door-assertion']
	if (!token && !downstream) return res.end('browser')
	const audience = downstream ? 'page-docs' : 'page-wiki'
	const email = token && await checkedEmail(token, req.method, audience).catch(() => false)
	if (!email) return res.writeHead(401).end()
	if (downstream) {
		// Withdraw this reader after the first read. Only the site's policy changes.
		if (!readers.delete(email)) return res.writeHead(403).end('docs denied')
		return res.end('docs allowed')
	}
	if (email !== 'owner@staff.example') return res.writeHead(401).end()
	if (req.url === '/signed/private') return res.writeHead(403).end('site denied')
	res.end('verified')
}).listen(8080)
