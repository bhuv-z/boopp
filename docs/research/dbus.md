# D-Bus research for boopp notifier

Scope: address grammar (F3 GUID fix), server GUID semantics, private no-service bus, activatable-name checks.
Method: primary sources fetched 2026-12-20. No shell; no commands were run. Nothing here is verified by execution.

Sources used:
- [S1] Spec v0.43, https://dbus.freedesktop.org/doc/dbus-specification.html
- [S2] dbus-daemon(1), https://dbus.freedesktop.org/doc/dbus-daemon.1.html
- [S3] Default session config, dbus 1.14.10, https://gitlab.freedesktop.org/dbus/dbus/-/raw/dbus-1.14.10/bus/session.conf.in

## 1. Address grammar (Server Addresses, unix transport)

Spec text [S1, "Server Addresses"]:
- "Server addresses consist of a transport name followed by a colon, and then an optional, comma-separated list of keys and values in the form key=value. Each value is escaped."
- "When connecting to a server, multiple server addresses can be separated by a semi-colon."
- Example from spec: `unix:path=/tmp/dbus-test`.

Unix transport keys [S1, "Server Address Format" under "Unix Domain Sockets"]: `path`, `dir`, `tmpdir`, `abstract`, `runtime`.
- `path` (path): "Path of the unix domain socket."
- `abstract` (string): "Unique string in the abstract namespace ... This key is only supported on platforms with abstract Unix sockets, of which Linux is the only known example."
- `runtime` (yes): "If set, its value must be yes."
- "Exactly one of the keys path , abstract , runtime , dir or tmpdir must be provided."
- Client (connectable) addresses carry `path` or `abstract`: "Unix addresses that specify tmpdir or dir are only listenable: the corresponding connectable address will specify either path or abstract."

Answers:
- `path` / `abstract` mutually exclusive: yes, by "Exactly one of the keys ... must be provided" [S1]. Spec does not spell out "at most one" in words; "exactly one" implies it.
- `guid` optional: spec says "A server may specify a key-value pair with the key guid" [S1]. Optional.
- `guid` at most once: NOT stated in S1. OPEN.
- Field separator: `,` between key=value pairs; `;` between addresses [S1].
- Key names are not escaped; only values are [S1: "Each value is escaped."].

Escaping rules [S1]:
- Optionally-escaped set: "[-0-9A-Za-z_/.\*]" (as rendered in S1; the rendered form contains a backslash, so the exact set is ambiguous; treat `%`-escaping of every other byte as the rule).
- "To escape, each byte (note, not character) which is not in the set of optionally-escaped bytes must be replaced with an ASCII percent ( % ) and the value of the byte in hex. The hex value must always be two digits, even if the first digit is zero."
- "To unescape, append each byte in the value; if a byte is an ASCII percent ( % ) character then append the following hex value instead. It is an error if a % byte does not have two hex digits following. It is an error if a non-optionally-escaped byte is seen unescaped."
- So `,` `;` `=` `%` and space in a value MUST be `%2C`, `%3B`, `%3D`, `%25`, `%20`.

## 2. GUID format and semantics

Spec text [S1, "Server Addresses"]:
- "A server may specify a key-value pair with the key guid and the value a hex-encoded 16-byte sequence. the section called "UUIDs" describes the format of the guid field. If present, this UUID may be used to distinguish one server address from another. A server should use a different UUID for each address it listens on."
- "The intent of the address UUID feature is to allow a client to avoid opening multiple identical connections to the same server, by allowing the client to check whether an address corresponds to an already-existing connection. Comparing two addresses is insufficient, because addresses can be recycled by distinct servers, and equivalent addresses may look different if simply compared as strings (for example, the host in a TCP address can be given as an IP address or as a hostname)."
- "Note that the address key is guid even though the rest of the API and documentation says "UUID," for historical reasons."

Format [S1, "UUIDs"]:
- "The UUID must contain 128 bits of data and be hex-encoded. The hex-encoded string may not contain hyphens or other non-hex-digit characters, and it must be exactly 32 characters long."

Auth-phase GUID [S1, "Authentication Protocol", OK command]:
- "The OK command has one argument, which is the GUID of the server. See the section called "Server Addresses" for more on server GUIDs."
- Server reply format: "OK <GUID in hex>".

Correction to the premise of the F3 brief: S1 does NOT define the GUID as bus/server identity. It defines it as an identifier of an ADDRESS (one per listen address), used to tell whether a client already has a connection to that address. Its stated purpose includes detecting address recycling, which is the reuse concern the brief raises. Spec does not say a mismatch means "different bus" in those words; it says comparing addresses alone is insufficient.

Consequence for F3: a client-side check can compare the `guid` the caller asked for with the OK-reply GUID after AUTH. The spec gives the format (32 hex) and that the OK argument is the server GUID. It does not define the mismatch action; that is a design choice for boopp.

## 3. Private bus with no activation services (dbus-daemon)

Spec and man page text:
- [S2] "The --session option is equivalent to "--config-file=/usr/share/dbus-1/session.conf" and the --system option is equivalent to "--config-file=/usr/share/dbus-1/system.conf"."
- [S2] "--config-file=FILE: Use the given configuration file."
- [S2] "--print-address[=DESCRIPTOR]: Print the address of the message bus to standard output, or to the given file descriptor. This is used by programs that launch the message bus."
- [S2] "--nofork: Force the message bus not to fork and become a daemon, even if the configuration file specifies that it should."
- [S2] "--fork: Force the message bus to fork and become a daemon, even if the configuration file does not specify that it should."
- [S2] "--nopidfile: Don't write a PID file even if one is configured in the configuration files."
- [S2] `<servicedir>`: "Adds a directory to search for .service files, which tell the dbus-daemon how to start a program to provide a particular well-known bus name."
- [S2] `<standard_session_servicedirs/>`: "requests a standard set of session service directories."
- [S2] `<servicehelper/>`: system bus only.
- [S2] `<listen>`: "Add an address that the bus should listen on." Example: `<listen>unix:path=/tmp/foo</listen>`.
- [S2] `<include>`: "Include a file ... at this point." `<includedir>`: "Include all files in <includedir>foo.d</includedir> at this point."
- [S2] Doctype required: `<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN" "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">`.

DEFAULT session config [S3, dbus-1.14.10 `bus/session.conf.in`]: contains `<type>session</type>`, `<keep_umask/>`, `<listen>` (build placeholder), `<standard_session_servicedirs />`, a `<policy context="default">` with `<allow send_destination="*" eavesdrop="true"/>`, `<allow eavesdrop="true"/>`, `<allow own="*"/>`, and `<include ignore_missing="yes">` of `session.conf`, `<includedir>session.d`, `session-local.conf`, plus `<limit>` entries. So the default session bus activates services from XDG dirs and `${datadir}`. Omitting `<standard_session_servicedirs />` and every `<servicedir>` removes the activation directories the default would search.

Note: S2 says `<standard_session_servicedirs/>` is "only relevant to the per-user-session bus daemon defined in /etc/dbus-1/session.conf". Minimal config must not include it.

Recommended minimal config (no servicedir, no standard dirs, no includes). `BUS_SOCKET_PATH` is a placeholder the caller fills with a path it owns:

```xml
<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:path=BUS_SOCKET_PATH</listen>
  <auth>EXTERNAL</auth>
  <policy context="default">
    <allow send_destination="*"/>
    <allow own="*"/>
  </policy>
</busconfig>
```

Basis: `<listen>`, `<auth>`, `<policy>` documented in [S2]; the `own="*"` and `send_destination="*"` allows mirror [S3]. `<auth>EXTERNAL</auth>`: [S2] "On non-Windows operating systems, allowing only the EXTERNAL authentication mechanism is strongly recommended."

Start command (no `--session`, so no default config is read):

```
dbus-daemon --config-file=BUS_CONF_PATH --nofork --nopidfile --print-address
```

- Reads the first stdout line as the address; the address contains `guid=` as a `unix:` key set by the daemon [S1 "Server Addresses"; daemon adds guid, not verified here].
- Without `--fork`/`<fork/>` the daemon stays in the foreground, so the caller owns the PID and must kill it.
- `--print-address` writes to stdout [S2].

## 4. ListActivatableNames / NameHasOwner

[S1, "Message Bus Interface: org.freedesktop.DBus"]:
- `ListActivatableNames`: "ARRAY of STRING ListActivatableNames ()". "Returns a list of all names that can be activated on the bus."
- `NameHasOwner`: "BOOLEAN NameHasOwner (in STRING name)". "Checks if the specified name exists (currently has an owner)." Reply: "Return value, true if the name exists".
- `ActivatableServicesChanged` signal: "This signal is sent when the list of activatable services, as returned by ListActivatableNames(), might have changed."

Expectation for a minimal no-servicedir bus: the activatable list should be empty. This is INFERENCE from "names that can be activated" plus no service directories configured [S2]. Not stated verbatim by any source here. Confirm with a test run before relying on "confirmed absence".

Also OPEN: whether the bus's own well-known name `org.freedesktop.DBus` appears in the list. Not checked against a primary source.

## Recommended rule

(a) GUID validation:
- Optional. If the caller's address contains `guid=`, its value MUST be exactly 32 hex digits `[0-9a-fA-F]{32}` [S1 "UUIDs"]. Otherwise reject.
- When present, PRESERVE the `guid=` pair in the address string handed to the child (queries and delivery). Do not drop it.
- Compare the expected GUID with the server GUID in the AUTH `OK` reply [S1]. Mismatch = different server; fail closed.
- Absent `guid=` is valid. No check then.

(b) Private no-service bus:
- Config: the minimal XML above, with `<listen>unix:path=...</listen>` set to a caller-owned path. Must NOT contain `<servicedir>`, `<standard_session_servicedirs/>`, `<standard_system_servicedirs/>`, `<include>`, or `<includedir>` [S2, S3].
- Start: `dbus-daemon --config-file=BUS_CONF_PATH --nofork --nopidfile --print-address`.
- Check: `ListActivatableNames` returns an empty array (inference, test before relying).

## Open items

- `guid` at most once per address: not stated in S1.
- Exact optionally-escaped set (backslash in S1 rendering): ambiguous.
- Minimal config policy: behavior with no `<policy>` for own/send not stated in S2; the rule above copies S3's default-context allows.
- ListActivatableNames empty result and whether `org.freedesktop.DBus` is listed: not verified by execution or primary source.
- No command was executed; all dbus-daemon behavior above is from man page text, not runs.

Sources:
- https://dbus.freedesktop.org/doc/dbus-specification.html · https://dbus.freedesktop.org/doc/dbus-daemon.1.html · https://gitlab.freedesktop.org/dbus/dbus/-/raw/dbus-1.14.10/bus/session.conf.in

## Policy and the receive side (2h probe)

Probe finding: a private bus with `<auth>EXTERNAL</auth>` and only `<allow send_destination="*"/>` plus `<allow own="*"/>` in `<policy context="default">` rejects every client at registration. The daemon logs `Rejected receive message, 0 matched rules` for the Hello `method_return` and for the `NameAcquired`/`NameLost` signals. Clients never reach `NameHasOwner` or `ListActivatableNames`. The policy grants send and own but no receive, so no receive rule matches and the message is dropped. The probe is the only evidence for the drop; it is not reproduced here (no shell).

Rule model [S2, dbus-daemon(1), "Policy" section]:
- "Rules with one or more of the receive_* family of attributes, or with the eavesdrop attribute and no others, are checked for each recipient of a message (there might be more than one recipient if the message is a broadcast or a connection is eavesdropping). The last rule that matches the message determines whether it may be received."
- Receive attributes: `receive_interface`, `receive_member`, `receive_error`, `receive_sender`, `receive_type`, `receive_path`, `receive_requested_reply`. Send side: `send_interface`, `send_member`, `send_error`, `send_broadcast`, `send_destination`, `send_destination_prefix`, `send_type`, `send_path`, `send_requested_reply`. The two families cannot share one rule: "You can't include both send_ and receive_ attributes on the same rule".
- "send_destination and receive_sender ... As a special case, send_destination="*" matches any message ... and receive_sender="*" similarly matches any message."
- "* matches any message (whether it has the relevant header field or not)."
- `receive_requested_reply`: "For <allow>, [send|receive]_requested_reply="true" is the default and indicates that only requested replies are allowed by the rule." It "only makes sense for reply messages (errors and method returns), and is ignored for other message types."
- Default when no rule matches: the man page gives no explicit no-match default for receive. It states the session bus "normally allows receiving any message" and the system bus "normally allows receiving any message that was not eavesdropped". The probe log shows the rejection path for a policy with no receive rule. Treat "deny when nothing matches" as the observed behaviour, not a documented rule.
- Context: "Policies are applied to a connection as follows: - all context="default" policies are applied". "Policies applied later will override those applied earlier." So a default-context receive allow applies to every connection, including the bus's own delivery of Hello replies and NameAcquired/NameLost.

Reference default (session.conf): the default session policy is `<policy context="default">` with `<allow send_destination="*" eavesdrop="true"/>`, `<allow eavesdrop="true"/>`, `<allow own="*"/>`, carried over from [S3] in the Research section above. The `eavesdrop="true"` allows are the receive-side allowances. This was NOT re-fetched in this pass: the dbus-1.14.10 raw URL returns an Anubis challenge and the master raw URL returns 404. Re-verify before quoting.

Corrected minimal policy (only `<policy>` changes; `<auth>EXTERNAL</auth>` kept; no `<servicedir>`, no `<standard_session_servicedirs/>`):

```xml
<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:path=BUS_SOCKET_PATH</listen>
  <auth>EXTERNAL</auth>
  <policy context="default">
    <allow send_destination="*"/>
    <allow own="*"/>
    <allow receive_sender="*"/>
  </policy>
</busconfig>
```

Why this rule and not others:
- `receive_sender="*"` matches any message regardless of header fields [S2 "*" rule]. It covers the Hello `method_return` (sender is the bus), `NameAcquired`/`NameLost`, and replies from peers. A bus-only narrower alternative is `<allow receive_sender="org.freedesktop.DBus"/>`; this covers the bus-originated messages but not peer replies, so it is insufficient for a notifier that calls a peer and expects a reply. The sender name for bus messages is not quoted from the spec here (OPEN).
- `receive_type` is not needed: an attribute left out of a rule does not restrict the match (INFERENCE from the rule model; the man page does not state this in words), so the rule matches every type.
- `receive_requested_reply` is not needed: the `allow` default is `"true"`, so a reply is allowed when it answers a pending call (the Hello reply does). Signals are not replies, so the attribute is ignored for them [S2].
- A `receive_type="signal"` rule is not needed for the same reason: `receive_sender="*"` already matches signals.

Is the minimal set sufficient? Per the man page, the `send` and `own` allows are already present and the single added receive rule matches every message the bus delivers. Sufficiency is INFERENCE from the rule semantics; not confirmed by a run.

Recommended correction: add `<allow receive_sender="*"/>` to `<policy context="default">`; keep `<auth>EXTERNAL</auth>` and the rest of the config unchanged.

Quotes list for the arbiter:
1. [S2] "Currently, the system bus has a default-deny policy for sending method calls and owning bus names, and a default-allow policy for receiving messages, sending signals, and sending a single success or error reply for each method call that does not have the NO_REPLY flag."
2. [S2] "The well-known session bus normally allows receiving any message, including eavesdropping."
3. [S2] "receive_sender="*" similarly matches any message."

Open items (2h probe):
- Exact no-match default for receive in `bus/policy.c`: not fetched (source not reachable in this pass).
- `session.conf.in` text at dbus-1.14.10: not re-verified (Anubis block); master raw URL 404.
- Spec "Message Bus Interface" and "Message Routing" sections: not reached (the fetched spec output was truncated before them). Hello/NameAcquired sender and routing rules are therefore unquoted; the sender `org.freedesktop.DBus` for bus messages is inferred.
- Whether `receive_sender="*"` is too broad for a private single-user bus: a policy decision, not a semantic gap.
- Probe not re-run; the correction is untested. Run the probe with the corrected XML before relying on it.

Sources (this section):
- https://dbus.freedesktop.org/doc/dbus-daemon.1.html (fetched in full; the policy section quoted above)
- https://dbus.freedesktop.org/doc/dbus-specification.html (fetched, truncated before the message bus section; used only for general notes)
- https://gitlab.freedesktop.org/dbus/dbus/-/raw/dbus-1.14.10/bus/session.conf.in (blocked by Anubis challenge; not re-read here)
