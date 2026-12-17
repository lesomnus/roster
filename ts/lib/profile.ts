import { clone, create, type MessageInitShape } from '@bufbuild/protobuf'
import { ProfileSchema, type Profile } from '#gen/roster/payday/holder_pb.js'

/** What a page changed of a profile: some of its fields, each replaced whole. */
export type ProfileChange = Partial<Omit<MessageInitShape<typeof ProfileSchema>, '$typeName'>>

/**
 * reprofiled is the profile a page sends to `Holder.Update`: everything that
 * was stored, as the page read it, with the fields it changed replaced.
 *
 * # Why a page does not build one of its own
 *
 * `Update` replaces the profile whole, and a profile grows. Both forms built
 * one out of the fields they drew and sent that, so whatever they did not draw
 * -- a field added after them, or one another page edits -- was cleared by the
 * next save. Starting from what was read, a field a page does not know is
 * sent back as it was, and so are what an organisation says of somebody where
 * the page is their own (`server/core/own.go`), without the page naming them.
 *
 * A field said as `undefined` is not changed.
 */
export function reprofiled(stored: Profile | undefined, changed: ProfileChange): Profile {
	const now: Record<string, unknown> = stored === undefined ? create(ProfileSchema) : clone(ProfileSchema, stored)
	// Made as a message of its own first, so a list of plain objects becomes
	// a list of messages, and then taken field by field.
	const made: Record<string, unknown> = create(ProfileSchema, changed)
	for (const [field, v] of Object.entries(changed)) {
		if (v !== undefined) now[field] = made[field]
	}

	return now as Profile
}
