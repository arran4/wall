# Explore and demonstrate Wall safely

Use a disposable populated instance to try the user interface, reproduce a bug, explain the workflow to another person, or capture authentic screenshots. This also gives another agent a known sample state independent of your production data.

Use a release archive's `wall` executable or the Gentoo `wall-cli` package:

```sh
wall scenario list
wall scenario show demonstration
wall scenario validate demonstration
wall scenario serve --listen localhost:8081 demonstration
```

Use `wall-cli` instead of `wall` if that is the installed binary. Open the printed local address and read the generated synthetic owner credentials from the private mode-0600 scenario result manifest. The manifest also contains the named card URLs. Do not publish that file or its generated tokens. Stop the server when finished.

The built-in demonstration is a fictional product launch involving Sam (the owner), Avery (engineering) and Morgan (design). It includes a mixed queue, assigned work, a blocked dependent, a scheduled follow-up, a closed card, a Long Card Description and attached evidence. The scenario uses actual domain actions and a migrated SQLite database. It starts fresh, does not reuse your configured Wall instance and cannot bind to a public listener. It does not require external AI providers, Git hosting accounts or real customer information.

## Suggested screenshot sequence

Use actual browser screenshots of the disposable scenario, not fabricated mockups.

1. **Queue:** show the mixed project work and filter controls. The README's first image is this view.
2. **Card:** open "Verify launch candidate on staging" from the queue. Show the task, notes, comments and evidence. The README's second image is this view.
3. **Dependencies:** open the Relationships or Rules tab to see the launch publication dependent. Show how a real successful source outcome moves the target into the appropriate queue. A before-and-after relationship pair can supplement the rule view below.
4. **Agent routing:** use the fictional Avery/Morgan assignments to illustrate a handoff, showing the correct queue and actor. **Screenshot slot:** add a scoped agent queue or offer screenshot; do not show credential or consent secrets.

![Linked-card dependency in the synthetic launch example](images/demo-rules.png)

The source is the staging acceptance card and the blocked target is the publication card. The target remains blocked until an actual matching source transition.

To regenerate the three included captures, from the repository root run:

```sh
CHROME_PATH=/path/to/chromium node scripts/capture-demo-screenshots.mjs /path/to/wall docs/images
```

The capture script starts its own disposable scenario, signs in only with the generated synthetic credentials, then closes its browser and server. It does not accept an external instance URL or credentials.

Capture at a readable desktop viewport, use consistently chosen light or dark mode, and check that no login form, manifest, token, local filename or credentials are visible. Use real UI state, descriptive alt text and short captions.

For recording a different synthetic dataset, creating a repeatable explicit time anchor, or defining your own fixture, see [executable application scenarios](cli.md#executable-application-scenarios-and-demos). A scenario can reproduce an application state, not verify a real hosted provider connection or carry out normal production work.

See [workflows](workflows.md) and [working with agents](agents.md) to understand what the demonstration illustrates.
