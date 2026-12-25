/** Russian plural form of a whole number. */
export function plural(number: number, one: string, few: string, many: string): string {
  const mod100 = Math.abs(number) % 100;
  if (mod100 >= 11 && mod100 <= 14) {
    return many;
  }
  switch (mod100 % 10) {
    case 1:
      return one;
    case 2:
    case 3:
    case 4:
      return few;
    default:
      return many;
  }
}
