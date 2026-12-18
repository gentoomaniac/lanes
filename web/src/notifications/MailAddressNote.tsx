/** The state of the address a mail feature goes to, which the copies and the summary describe alike. */
export type AddressState = "on" | "refused" | "unconfirmed" | "off" | "unavailable";

interface Props {
  state: AddressState;
  email: string;
  /** What is turned on, in a sentence: "mail copies" or "the summary email". */
  feature: string;
}

/** The line under the switch of a mail feature: where the mails go, that a link comes first, or why it is off. */
export function MailAddressNote({ state, email, feature }: Props) {
  switch (state) {
    case "on":
      return <p className="hint">The mails go to {email}. Each one has a link that turns {feature === "mail copies" ? "them" : "it"} off.</p>;
    case "unconfirmed":
      return <p className="hint">Turning this on first mails a link to {email}; {feature} starts once you opened it.</p>;
    case "refused":
      return <p className="form-error">The mail server refused {email}, so mail copies and the summary email were turned off. Turn {feature} on to try again.</p>;
    default:
      return null;
  }
}
