---
title: Start without the state
description: Adopt one root from its code when its state is gone.
---

For a root whose state you cannot get. You need its code, credentials that
can read and tag, and a [records bucket](../bucket/), never created for you.

First remove the platform's webhook or app from the repositories, and its
cloud role or its right to untag `tofu-*` tags.

```
choudoufu init && choudoufu live-check   # 1. after writing estate.chdf.hcl
choudoufu live-import -pairs-from=ci.log > pairs.jsonl   # 2. pairs
choudoufu live-import -ids=pairs.jsonl   # 3. dry run
choudoufu live-import -ids=pairs.jsonl -approve   # 4. tags
choudoufu plan   # 5
```

Never apply a plan that shows a create for something that exists.

[The runbook](https://github.com/INTENTIUS/choudoufu/blob/main/live/COLD-START.md)
covers each step, backing out, and older versions.
