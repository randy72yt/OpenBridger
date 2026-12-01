/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
/**
 * Utilities for managing authentication-related browser storage
 */

const STORAGE_KEYS = {
  AFFILIATE: 'aff',
  STATUS: 'status',
} as const

const AFFILIATE_TTL_MS = 30 * 24 * 60 * 60 * 1000

interface StoredAffiliateRecord {
  code: string
  expiresAt: number
}

/**
 * Get affiliate code from localStorage (supports 30-day TTL JSON record as well
 * as legacy plain-string storage values).
 */
export function getAffiliateCode(): string {
  if (typeof window === 'undefined') return ''
  try {
    const raw = window.localStorage.getItem(STORAGE_KEYS.AFFILIATE)
    if (!raw) return ''
    if (raw.startsWith('{')) {
      const parsed = JSON.parse(raw) as Partial<StoredAffiliateRecord>
      if (!parsed.code || typeof parsed.code !== 'string') {
        return ''
      }
      if (typeof parsed.expiresAt === 'number' && Date.now() > parsed.expiresAt) {
        window.localStorage.removeItem(STORAGE_KEYS.AFFILIATE)
        return ''
      }
      return parsed.code.trim()
    }
    return raw.trim()
  } catch (error) {
    // eslint-disable-next-line no-console
    console.error('Failed to get affiliate code:', error)
    return ''
  }
}

/**
 * Save affiliate code to localStorage with a 30-day attribution window.
 */
export function saveAffiliateCode(code: string): void {
  if (typeof window === 'undefined') return
  const trimmed = code.trim()
  if (!trimmed || trimmed.length > 32) return
  try {
    const payload: StoredAffiliateRecord = {
      code: trimmed,
      expiresAt: Date.now() + AFFILIATE_TTL_MS,
    }
    window.localStorage.setItem(STORAGE_KEYS.AFFILIATE, JSON.stringify(payload))
  } catch (error) {
    // eslint-disable-next-line no-console
    console.error('Failed to save affiliate code:', error)
  }
}
