export function isAstra63(model: string): boolean {
  return /^gpt-6\.3-astra(?:-\d{4}-\d{2}-\d{2})?$/i.test(model.trim())
}

export const astraFixedEfforts = ['low', 'medium', 'high', 'xhigh', 'max']
