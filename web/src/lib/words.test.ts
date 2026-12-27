import { describe, expect, it } from 'vitest'
import { splitWords } from './words'

describe('splitWords', () => {
  it('splits the module attribution off the words', () => {
    expect(splitWords('Ваш ассистент говорит: «Решите капчу и нажмите „Готово“»')).toEqual({
      lead: 'Ваш ассистент говорит:',
      words: '«Решите капчу и нажмите „Готово“»',
    })
    expect(splitWords('Your assistant says: “Solve it”')).toEqual({ lead: 'Your assistant says:', words: '“Solve it”' })
  })

  it('keeps text without a short lead whole', () => {
    for (const text of [
      'Solve the captcha and tap Done',
      ': starts with a colon',
      'Your assistant says:',
      'Your assistant says: ',
      'A rather long sentence that goes on for well over the limit: then words',
      '«Quoted»: not a lead',
      'Time 12:30 now',
      '',
    ]) {
      expect(splitWords(text)).toEqual({ lead: '', words: text })
    }
  })
})
