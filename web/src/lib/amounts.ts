// Amounts as a person reads them: counts, short counts, money.

import { formatNumber } from "@/lib/i18n";

/** A count as people read it: 116445 as "116,445". Not for keys, ids or what goes in a field. */
export const count = (n: number | undefined) => formatNumber(n ?? 0);

const compact = new Intl.NumberFormat(undefined, { notation: "compact", maximumFractionDigits: 1 });

/** A large count in short: 116445 as "116.4K", for token counts. */
export const shortCount = (n: number) => compact.format(n);

const usd = new Intl.NumberFormat(undefined, { style: "currency", currency: "USD", maximumFractionDigits: 2 });

/** An amount in US dollars, as a program tells what a run cost: "$0.42". Under a cent, see run-facts. */
export const dollars = (n: number) => usd.format(n);
