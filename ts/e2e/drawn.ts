/**
 * What a browser made of an image, read from inside the page: an `<img>` with
 * an address is not yet a picture anybody sees.
 *
 * This file is compiled for node, which has no DOM: the shape below is as much
 * of an image element as it reads.
 *
 * @module
 */

import type { Locator } from '@playwright/test'

/** drawn is how wide the image `img` shows was decoded, and 0 for one that did not load. */
export function drawn(img: Locator): Promise<number> {
	return img.evaluate((v) => {
		const i = v as unknown as { complete: boolean; naturalWidth: number }

		return i.complete ? i.naturalWidth : 0
	})
}
