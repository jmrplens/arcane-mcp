// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// The maintainer's schema.org node, read when the build starts
// (src/lib/canonical-person.mjs). Only what the components use is typed.
declare module "virtual:canonical-person" {
	const person: { "@type": "Person"; "@id": string; name: string; url: string; sameAs?: string[] };
	export default person;
}
