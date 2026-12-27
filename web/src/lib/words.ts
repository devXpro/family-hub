/** The longest attribution split off a session's words: a short lead such as «Ваш ассистент говорит:». */
const MAX_LEAD = 48

/** Quote marks: a lead that holds one is part of the words, not an attribution. */
const QUOTES = /["'«»„“”‘’‚‹›「」『』]/

/**
 * splitWords splits a live session's words into the module's attribution and the words themselves, so the viewer can
 * draw the lead in the secondary colour (FORKS.md Part L, «Ваш ассистент говорит: «…»»). The lead is the text up to the
 * first «: » when it is short, has no quote marks and words follow it; any other text is all words. Text only: the
 * caller draws both parts as text.
 */
export function splitWords(text: string): { lead: string; words: string } {
  const i = text.indexOf(': ')
  if (i < 1 || i + 1 > MAX_LEAD) return { lead: '', words: text }
  const lead = text.slice(0, i + 1)
  const words = text.slice(i + 2).trimStart()
  if (!words || QUOTES.test(lead)) return { lead: '', words: text }
  return { lead, words }
}
