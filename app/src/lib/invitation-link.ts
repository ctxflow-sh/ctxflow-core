/** The link a person opens to answer the invitation `id`, built on the public base URL of the instance. */
export function invitationLink(baseUrl: string, id: string): string {
  return `${baseUrl}/accept-invitation/${id}`;
}
