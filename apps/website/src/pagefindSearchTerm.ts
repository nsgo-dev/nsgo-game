// The index folds a qualified Go name into one term. Send it to Pagefind without
// the dot so browser language segmentation does not split the two identifiers.
const qualifiedGoName = /^\p{Lu}[\p{L}\p{Nd}_]*\.\p{Lu}[\p{L}\p{Nd}_]*$/u

export function pagefindSearchTerm(term: string): string {
  return qualifiedGoName.test(term.trim()) ? term.replace('.', '') : term
}

// Prefer exact terms over prefix matches inside API names.
export const pagefindRanking = { termSimilarity: 8 }
