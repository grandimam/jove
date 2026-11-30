import ReactMarkdown from "react-markdown"
import remarkGfm from "remark-gfm"

// Markdown renders a task spec. react-markdown never renders raw HTML and
// strips javascript: links, so specs people typed can't inject anything.
export function Markdown({ children }: { children: string }) {
  return (
    <div className="markdown text-sm leading-relaxed">
      <ReactMarkdown
        remarkPlugins={[remarkGfm]}
        components={{
          a: ({ node: _node, ...props }) => <a {...props} target="_blank" rel="noopener noreferrer" />,
        }}
      >
        {children}
      </ReactMarkdown>
    </div>
  )
}
