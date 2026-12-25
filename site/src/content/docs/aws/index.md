---
title: AWS
description: Two tags mark each resource. Your IAM decides who changes it.
---
Your org already has tags, governs who may write them and fences roles by them.
This is [ABAC](https://docs.aws.amazon.com/IAM/latest/UserGuide/introduction_attribute-based-access-control.html).
Most of your tooling finds its targets by asking the cloud for those tags.
OpenTofu remembers its targets in a state file, and a resource belongs to the
root whose state lists it. So ownership is kept twice, and every change of
owner has to be made in both.

choudoufu is a build of OpenTofu that asks. It finds each resource by its tags
and reads them before every action. The backend still keeps one record per
resource.

- [Adopt](/choudoufu/aws/adopt/): bring resources under management.
- [Gate](/choudoufu/aws/gate/): scope roles by the owner tag.
- [Operate](/choudoufu/aws/operate/): rename, remove, scale, apply from CI.
- [Compatibility](/choudoufu/aws/compatibility/): what plans.
