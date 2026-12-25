---
title: AWS
description: Two tags mark each resource. Your IAM decides who changes it.
---
Your org already has tags, governs who may write them and fences roles by them.
This is [ABAC](https://docs.aws.amazon.com/IAM/latest/UserGuide/introduction_attribute-based-access-control.html).
OpenTofu can see those tags, and for ownership it treats its own state file as
the authority. So ownership is kept twice, and every change of owner has to be
made in both.

choudoufu is a build of OpenTofu that treats the tag as the authority. It finds
each resource by its tags and reads them before every action. The backend
stays, and ownership is decoupled from it.

- [Adopt](/choudoufu/aws/adopt/): bring resources under management.
- [Gate](/choudoufu/aws/gate/): scope roles by the owner tag.
- [Operate](/choudoufu/aws/operate/): rename, remove, scale, apply from CI.
- [Compatibility](/choudoufu/aws/compatibility/): what plans.
