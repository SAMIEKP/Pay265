export function HomePage() {
  return <PageHeading title="Home" />
}

function PageHeading({ title }: { title: string }) {
  return <h1 className="page-heading">{title}</h1>
}
