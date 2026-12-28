# Linked card actions

On a Wall card, open **Linked card actions** to create a directional relation to another Wall card. A relation says *when this source card newly meets these conditions, and the target currently meets its conditions, apply these actions*. Paste the other card's ID or Wall URL; direction can be incoming or outgoing.

- Source and optional target conditions combine status, **all** listed labels present, **none** present, and optionally **at least one** present. The condition table shows which currently match.
- Actions can set a target status, add labels and remove labels together. For example, source status `done` plus all of `checks:passed,review:approved`, none of `hold,outcome:failed`, target status `blocked` → target status `inbox`. The target guard prevents reopening a card that has since been moved manually; deferral and other metadata are unchanged.
- Workflow labels are **not access tags**. They are ordinary exact card metadata, including strings such as `outcome:failed`. Creating, removing, or matching such a label does not change visibility. Access tags remain separate even if their strings coincide.
- An agent-triggered action can run only if both cards remain in that agent's current exact scope. The owner can configure and run cross-scope relations. Agents cannot change rule configuration.
- Adding a rule does not replay old events or automatically change an already eligible card. A later false-to-true condition transition is required. The target condition is checked at that time; a skipped action does not automatically retry merely because the target later changes.
- Relations may form acyclic chains. For several prerequisites on separate cards, configure each completion to add a distinct label to a checklist card and each reopening to remove it. Then configure the checklist's all-label condition to unblock the dependent card. A separate failed label can be excluded with the none condition. Cycles are rejected.
- Disable a rule to prevent future runs; its last outcome remains visible to the owner. Add a replacement rule to change it. Rule outcomes and resulting card metadata changes are committed together with the initiating update; conditional/update-event replay does not repeat a committed action.

External issue URLs are references only. A future verified event adapter may update a corresponding Wall card; the application does not infer completion from URLs or make unauthenticated external requests. In particular, an external close reason alone need not imply completion.
