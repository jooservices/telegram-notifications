const time = new Intl.DateTimeFormat("en-GB", { day: "2-digit", month: "short", hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false });

export function formatTime(iso?: string | null): string {
  return iso ? time.format(new Date(iso)) : "never";
}

export function formatCount(n: number): string {
  return n.toLocaleString("en-US");
}
