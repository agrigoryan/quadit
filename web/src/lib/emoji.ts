// Whether some text is an emoji, and nothing else: a picture, with what may
// join or shade one (a skin tone, the joiner of a sequence, the selector
// that asks for the picture form, a flag's letters), or a keycap.

const EMOJI_PARTS =
  /^(?:\p{Extended_Pictographic}|\p{Regional_Indicator}|\p{Emoji_Modifier}|‍|️|[\u{E0020}-\u{E007F}])+$/u;
const PICTURE = /\p{Extended_Pictographic}|\p{Regional_Indicator}/u;
const KEYCAP = /^[0-9#*]️?⃣$/u;

/** True for "🦁", "👩🏽‍💻", "🇫🇷" or "1️⃣"; false for letters, digits, and text with an emoji among them. */
export const isEmoji = (text: string) => KEYCAP.test(text) || (EMOJI_PARTS.test(text) && PICTURE.test(text));
