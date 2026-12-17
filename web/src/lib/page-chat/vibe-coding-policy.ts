export interface VibeCodingPolicy {
	isProduction: boolean;
	isAdmin: boolean;
	canVibeCode: boolean;
}

export type CodeModifyDecision =
	| 'not_code_modify'
	| 'allow'
	| 'reject_production'
	| 'reject_unauthorized';

const SOURCE_FILE_RE = /\b[\w./-]+\.(?:svelte|tsx?|jsx?|go|css|scss|html|sql|toml|ya?ml)\b/i;

const CODE_MODIFY_EN_RE =
	/\b(?:vibe[\s-]?cod(?:e|ing)|(?:modify|edit|change|update|fix|refactor|rewrite|implement|patch)\s+(?:the\s+)?(?:code|source|file|component|dialog|window|app|page|button|icon|ui|css|style|layout|bug|handler|endpoint)|add\s+(?:a\s+|an\s+|the\s+)?[\w\s-]{0,30}?\b(?:icon|button|toggle|pin|sticky|tab|menu|field|filter|feature|dialog|window|widget|app|shortcut|component|endpoint|route)\b|turn\s+(?:the\s+|this\s+)?dialog\s+into|change\s+(?:the\s+|this\s+)?dialog\s+(?:as|into|to))\b/i;

const CODE_MODIFY_ZH_RE =
	/(?:修改|改动?|编辑|更新|修复|重构|实现|添加|增加|加上|加一个|加个).{0,16}(?:代码|源码|组件|弹窗|对话框|窗口|按钮|图标|功能|样式|布局|页面|接口|应用|bug)|(?:把|将).{0,12}(?:弹窗|对话框).{0,8}(?:改成|变为|变成)/;

/**
 * Heuristic check for whether a user's desktop chat message is asking to modify
 * application code / UI (vibe coding) rather than operating an existing app.
 */
export function looksLikeCodeModifyRequest(text: string): boolean {
	const trimmed = text.trim();
	if (!trimmed || trimmed.startsWith('/')) return false;
	return (
		SOURCE_FILE_RE.test(trimmed) ||
		CODE_MODIFY_EN_RE.test(trimmed) ||
		CODE_MODIFY_ZH_RE.test(trimmed)
	);
}

/** Evaluates whether a message should be allowed or rejected under the vibe-coding policy. */
export function evaluateCodeModifyAccess(
	text: string,
	policy: VibeCodingPolicy
): CodeModifyDecision {
	if (!looksLikeCodeModifyRequest(text)) return 'not_code_modify';
	if (policy.isProduction) return 'reject_production';
	if (!policy.isAdmin || !policy.canVibeCode) return 'reject_unauthorized';
	return 'allow';
}
