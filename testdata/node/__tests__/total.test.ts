import { test, expect } from 'vitest'
import { total } from '../src/total'
test('sum', () => expect(total([1, 2])).toBe(3))
