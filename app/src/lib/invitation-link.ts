/** The link a person opens to answer the invitation `id` on this instance. */
export function invitationLink(id: string): string {
  return `${location.origin}/accept-invitation/${id}`;
}
