"use client";
import Link from "next/link";
import { usePathname } from "next/navigation";

const items = [
  ["/", "Dashboard"],
  ["/employees", "Employees"],
  ["/attendance", "Attendance"],
  ["/payroll", "Payroll runs"],
  ["/service-charge", "Service charge"],
  ["/face", "Face attendance"],
  ["/integration", "Digitory integration"],
];

export default function Nav() {
  const path = usePathname();
  return (
    <nav>
      {items.map(([href, label]) => {
        const on = href === "/" ? path === "/" : path.startsWith(href);
        return (
          <Link key={href} href={href} className={on ? "on" : ""}>
            {label}
          </Link>
        );
      })}
    </nav>
  );
}
