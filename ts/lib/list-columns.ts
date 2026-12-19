// Share headings and geometry between the first loading frame and the live tables.
export const column = {
	name: { field: 'Name', width: 208 },
	email: { field: 'Email address', width: 320, grow: true },
	created: { field: 'Created', width: 184 },
	description: { field: 'Description', width: 320, grow: true },
	site: { field: 'Site', width: 188 },
	actsAs: { field: 'Acts as', width: 208, grow: true },
	source: { field: 'Source', width: 144 },
	methods: { field: 'Methods', width: 320 },
	role: { field: 'Role', width: 240, grow: true },
	joined: { field: 'Joined', width: 160 },
}

export const auditColumns = [
	{ field: 'Created', width: 196 },
	{ field: 'Actor', width: 168 },
	{ field: 'Action', width: 440, grow: true },
	{ field: 'Object', width: 244 },
]

export const accessColumns = [
	{ field: 'Created', width: 184 }, { field: 'Actor', width: 172 },
	{ field: 'Type', width: 104 }, { field: 'Action', width: 340, grow: true },
	{ field: 'Result', width: 168 }, { field: 'Subjects', width: 100 },
]
