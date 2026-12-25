// `@lesomnus/roster/rstr`: the descriptors of the three of roster's services an
// app's own server answers about the person signed in to it, for the page's
// client of that server. The server's half is roster's Go package `relay`.
//
// The client is made with the page's own transport, at the app's own origin.
// No page calls roster itself.
//
// The three are roster's own services, whole, and an app's server answers these
// methods of them:
//
//   - `HolderService`: `Get` and `Portrait`
//   - `EmailService`: `List`
//   - `ApiKeyService`: `Get`, `List` and `Revoke`
//
// **Every other method of the three is `Unimplemented` there.**
//
// Take a version that was released at or before the commit of roster the app's
// server is built on, so that the page asks for nothing the server has not
// heard of. npm records the commit a version was built from, as `gitHead` and
// in its provenance.
//
// Everything of six files: the three services and the three rows they answer.
// `gen/` is copied from `ts/gen/` by `scripts/gen.mjs`, and git ignores it.
export * from '../../gen/app/apikey_pb.js'
export * from '../../gen/app/apikey_svc_pb.js'
export * from '../../gen/app/email_pb.js'
export * from '../../gen/app/email_svc_pb.js'
export * from '../../gen/roster/payday/holder_pb.js'
export * from '../../gen/roster/payday/holder_svc_pb.js'
