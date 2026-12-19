import type { GenMessage } from '@bufbuild/protobuf/codegenv2'
import { create, type DescMessage, type DescMethodUnary, type Message, type MessageInitShape, type MessageShape } from '@bufbuild/protobuf'
import type { Entry } from '@lesomnus/payday/query'
import { useApp, useQuery } from '@lesomnus/payday/react'
import { useCallback, useEffect, useMemo, useState } from 'react'

/** Keep loaded pages subscribed to the shared query store. */
export function ListPage<I extends DescMessage, O extends DescMessage>(props: {
	method: DescMethodUnary<I, O>
	after: string
	input: MessageInitShape<I>
	onRead: (after: string, entry: Entry<MessageShape<O>>) => void
}): null {
	const { after, onRead } = props
	const entry = useQuery(props.method, props.input)
	useEffect(() => onRead(after, entry), [after, entry, onRead])
	return null
}

/** Follow the response cursors and hold previous pages during a load or retry. */
export function useListPages<Page extends Message & { next: string }>() {
	const [limit, askFor] = useState(1)
	const [pages, setPages] = useState(() => new Map<string, Entry<Page>>())
	const [retrying, setRetrying] = useState<Entry<Page>>()
	const { queries } = useApp()

	const received = useCallback((after: string, entry: Entry<Page>) => {
		setPages((current) => current.get(after) === entry ? current : new Map(current).set(after, entry))
	}, [])

	// Follow the current cursor chain if an earlier page is refreshed.
	const { cursors, after, tail } = useMemo(() => {
		const cursors = ['']
		let after = ''
		let tail = pages.get(after)
		while (cursors.length < limit && tail?.state === 'ok' && tail.data?.next && !cursors.includes(tail.data.next)) {
			after = tail.data.next
			cursors.push(after)
			tail = pages.get(after)
		}
		return { cursors, after, tail }
	}, [limit, pages])
	const next = tail?.state === 'ok' && tail.data?.next
	const hasMore = !!next && !cursors.includes(next)
	const loadMore = useCallback(() => askFor((count) => Math.max(count, limit + 1)), [limit])
	const pending = tail === undefined || tail.state === 'pending' || tail === retrying
	const failure = tail?.state === 'error' && !pending ? tail : undefined

	function retry<I extends DescMessage, O extends DescMessage>(
		method: DescMethodUnary<I, O>,
		input: (after: string) => MessageInitShape<I>,
	) {
		if (failure === undefined) return
		return () => {
			setRetrying(failure)
			queries.forget(method, create(method.input, input(after)))
		}
	}

	return { cursors, pages, received, pending, failure, retry, onMore: hasMore ? loadMore : undefined }
}

export function useAccessList<I extends DescMessage, Page extends Message & { next: string; items: Message[] }>(
	method: DescMethodUnary<I, GenMessage<Page>>,
	input: MessageInitShape<I>,
	enabled: boolean,
) {
	const { cursors, pages, received, onMore, pending, failure, retry } = useListPages<Page>()
	const pageInput = (after: string) => ({ ...input, after, size: 100 })
	useEffect(() => {
		if (enabled) onMore?.()
	}, [enabled, onMore])

	const items: Page['items'][number][] = []
	if (enabled) {
		for (const after of cursors) items.push(...(pages.get(after)?.data?.items ?? []))
	}
	return {
		items,
		pending: enabled && (pending || onMore !== undefined),
		unavailable: !enabled || failure !== undefined,
		onRetry: enabled ? retry(method, pageInput) : undefined,
		subscriptions: enabled && cursors.map((after) => (
			<ListPage key={after} method={method} after={after} input={pageInput(after)} onRead={received} />
		)),
	}
}
