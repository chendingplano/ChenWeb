// CodeMirror 6 for the Chat Explorer: a read-only view for text previews and the plain text
// editor. The language comes from the file name and loads on demand.
import { basicSetup } from 'codemirror';
import { Compartment, EditorState, type Extension } from '@codemirror/state';
import { EditorView, keymap } from '@codemirror/view';
import { LanguageDescription } from '@codemirror/language';
import { languages } from '@codemirror/language-data';
import { oneDark } from '@codemirror/theme-one-dark';

export type CodeViewOptions = {
	doc: string;
	fileName: string;
	readOnly?: boolean;
	darkMode?: boolean;
	onChange?: (text: string) => void;
	onSave?: () => void;
};

const base = EditorView.theme({
	'&': { height: '100%', fontSize: '12px' },
	'.cm-scroller': { fontFamily: 'ui-monospace, SFMono-Regular, Menlo, monospace' }
});

/** Makes a CodeMirror view in parent. Command-S / Ctrl-S calls onSave. */
export function createCodeView(parent: HTMLElement, options: CodeViewOptions): EditorView {
	const language = new Compartment();
	const extensions: Extension[] = [
		basicSetup,
		base,
		language.of([]),
		EditorView.lineWrapping,
		EditorState.readOnly.of(!!options.readOnly),
		EditorView.editable.of(!options.readOnly),
		keymap.of([
			{
				key: 'Mod-s',
				preventDefault: true,
				run: () => {
					options.onSave?.();
					return true;
				}
			}
		]),
		EditorView.updateListener.of((update) => {
			if (update.docChanged) options.onChange?.(update.state.doc.toString());
		})
	];
	if (options.darkMode) extensions.push(oneDark);
	const view = new EditorView({ parent, state: EditorState.create({ doc: options.doc, extensions }) });
	const description = LanguageDescription.matchFilename(languages, options.fileName);
	description
		?.load()
		.then((support) => view.dispatch({ effects: language.reconfigure(support) }))
		.catch(() => {});
	return view;
}

/** Replaces a view's whole text. */
export function setCodeText(view: EditorView, text: string) {
	view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: text } });
}

/** CodeMirror keeps "\n"; a file written with Windows line endings is sent back with them. */
export function withLineEnding(text: string, ending: 'lf' | 'crlf'): string {
	return ending === 'crlf' ? text.replace(/\r?\n/g, '\r\n') : text;
}
